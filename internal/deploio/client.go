// Package deploio reads and changes Deploio resources through the Nine API.
package deploio

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/rest"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/renuo/deploio-cli/internal/cache"
	"github.com/renuo/deploio-cli/internal/nctl/api"
)

const (
	apiContext = "nineapis.ch"
	logsURL    = "https://logs.deplo.io"
)

// Error is a failed call to the Nine API.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func failed(err error) error {
	if err == nil {
		return nil
	}
	return &Error{strings.TrimSpace(err.Error())}
}

type Org struct {
	Name    string `json:"name"`
	Current bool   `json:"current"`
}

// Client is the connection to the Nine API plus what is cached of it.
type Client struct {
	// DryRun skips every change. Reads still happen.
	DryRun bool
	Cache  *cache.Store
	// API is connected on first use; tests set it.
	API *api.Client
	// MetricsURL is where the metrics are read from; tests set it.
	MetricsURL string

	connect sync.Once
	connErr error

	mu      sync.Mutex
	orgs    []Org
	orgsSet bool
	apps    []Obj
	appsSet bool
}

func New(dryRun bool) *Client {
	return &Client{DryRun: dryRun, Cache: cache.Default()}
}

var credentials = api.KeyringCredentials{OnFallback: func(string, error) {}}

// api returns the API client of the login, in its default project.
func (c *Client) api() (*api.Client, error) {
	c.connect.Do(func() {
		if c.API != nil {
			return
		}
		ctx := context.Background()
		client, err := api.New(ctx, cmp.Or(os.Getenv("NCTL_API_CLUSTER"), apiContext), "",
			api.WithCredentials(credentials),
			api.DefaultAnnotations(api.ManagedByAnnotation, "deploio"),
		)
		if err == nil {
			err = authorizeInProcess(client)
		}
		if err != nil {
			c.connErr = &Error{fmt.Sprintf("%v\nLog in with: deploio login", err)}
			return
		}
		c.API = client
	})
	return c.API, c.connErr
}

// in returns the API client for one project.
func (c *Client) in(project string) (*api.Client, error) {
	base, err := c.api()
	if err != nil || project == "" {
		return base, err
	}
	client := *base
	client.Project = project
	return &client, nil
}

// authorizeInProcess gets tokens in this process. The kubeconfig names a
// program that prints the token (nctl or deploio); client-go would start it
// for every new token.
func authorizeInProcess(client *api.Client) error {
	config, err := inProcess(client.Config)
	if err != nil {
		return err
	}
	scheme, err := api.NewScheme()
	if err != nil {
		return err
	}
	client.WithWatch, err = runtimeclient.NewWithWatch(config, runtimeclient.Options{Scheme: scheme})
	return err
}

// inProcess returns a copy of config that adds the token of the login to
// every request instead of starting the exec plugin of the kubeconfig.
func inProcess(config *rest.Config) (*rest.Config, error) {
	if config.ExecProvider == nil {
		return config, nil
	}
	tokens := &tokenCache{exec: config.ExecProvider}
	authorized := rest.CopyConfig(config)
	authorized.ExecProvider = nil
	authorized.WrapTransport = func(next http.RoundTripper) http.RoundTripper {
		return roundTripper(func(req *http.Request) (*http.Response, error) {
			token, err := tokens.get(req.Context())
			if err != nil {
				return nil, err
			}
			req = req.Clone(req.Context())
			req.Header.Set("Authorization", "Bearer "+token)
			return next.RoundTrip(req)
		})
	}
	return authorized, nil
}

// tokenTTL is how long a token is reused before asking the store again.
// Tokens of the Nine API are valid for longer.
const tokenTTL = time.Minute

type tokenCache struct {
	exec    *clientcmdapi.ExecConfig
	mu      sync.Mutex
	token   string
	fetched time.Time
}

func (t *tokenCache) get(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token != "" && time.Since(t.fetched) < tokenTTL {
		return t.token, nil
	}
	token, err := api.GetTokenFromExecConfig(ctx, t.exec, credentials)
	if err != nil {
		return "", err
	}
	t.token, t.fetched = token, time.Now()
	return token, nil
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// runtimeConfig is the connection to the cluster the apps run on, for
// exec and metrics.
func runtimeConfig(ctx context.Context, client *api.Client) (*rest.Config, error) {
	config, err := client.DeploioRuntimeConfig(ctx)
	if err != nil {
		return nil, err
	}
	return inProcess(config)
}

func fileStamp(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", path, info.ModTime().UnixNano(), info.Size())
}

// ContextStamp changes whenever the kubeconfig is written, which happens on
// login, logout and organization switch. Cached data is tied to it.
func ContextStamp() string {
	path := os.Getenv("KUBECONFIG")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "none"
		}
		path = filepath.Join(home, ".kube", "config")
	}
	if stamp := fileStamp(strings.Split(path, string(os.PathListSeparator))[0]); stamp != "" {
		return stamp
	}
	return "none"
}

// Organizations

// GetOrgs returns the organizations of the login. The answer is kept in
// memory and on disk until the login or the organization changes.
func (c *Client) GetOrgs() ([]Org, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.orgsSet {
		return c.orgs, nil
	}

	stamp := ContextStamp()
	var orgs []Org
	if c.Cache != nil && c.Cache.Get("orgs", stamp, time.Hour, &orgs) {
		c.orgs, c.orgsSet = orgs, true
		return orgs, nil
	}
	orgs, err := c.readOrgs()
	if err != nil {
		return nil, failed(err)
	}
	c.orgs, c.orgsSet = orgs, true
	if c.Cache != nil && len(orgs) > 0 {
		c.Cache.Set("orgs", stamp, orgs)
	}
	return orgs, nil
}

func (c *Client) readOrgs() ([]Org, error) {
	client, err := c.api()
	if err != nil {
		return nil, err
	}
	current, err := client.Organization()
	if err != nil {
		return nil, err
	}
	user, err := c.user(context.Background())
	if err != nil {
		return nil, err
	}
	names := user.Orgs
	found := false
	for _, name := range names {
		found = found || name == current
	}
	if !found {
		names = append(names, current)
	}
	orgs := make([]Org, len(names))
	for i, name := range names {
		orgs[i] = Org{Name: name, Current: name == current}
	}
	return orgs, nil
}

// CurrentOrg returns "" when it is unknown.
func (c *Client) CurrentOrg() string {
	orgs, _ := c.GetOrgs()
	for _, org := range orgs {
		if org.Current {
			return org.Name
		}
	}
	return ""
}

// ForgetContext drops everything that depends on the login or organization.
func (c *Client) ForgetContext() {
	c.mu.Lock()
	c.orgs, c.orgsSet = nil, false
	c.mu.Unlock()
	if c.Cache != nil {
		c.Cache.Delete("orgs")
	}
	c.ForgetApps()
}
