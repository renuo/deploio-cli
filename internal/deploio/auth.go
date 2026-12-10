package deploio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"golang.org/x/oauth2/clientcredentials"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientauthenticationv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"

	"github.com/renuo/deploio-cli/internal/nctl/api"
	"github.com/renuo/deploio-cli/internal/nctl/api/config"
	"github.com/renuo/deploio-cli/internal/nctl/format"
	"github.com/renuo/deploio-cli/internal/nctl/kubeconfig"
)

// The login of the Nine API, as nctl uses it.
const (
	apiURL    = "https://nineapis.ch"
	issuerURL = "https://auth.nine.ch/auth/realms/pub"
	clientID  = "nineapis.ch-f178254"
)

type User struct {
	Email        string   `json:"email"`
	Organization string   `json:"organization"`
	Project      string   `json:"project"`
	Orgs         []string `json:"organizations"`
}

func (c *Client) user(ctx context.Context) (*api.UserInfo, error) {
	client, err := c.api()
	if err != nil {
		return nil, err
	}
	token := client.Token(ctx)
	if token == "" {
		return nil, errors.New("not logged in")
	}
	return api.GetUserInfoFromToken(token)
}

// Whoami returns the account and the organization in use.
func (c *Client) Whoami() (*User, error) {
	client, err := c.api()
	if err != nil {
		return nil, err
	}
	org, err := client.Organization()
	if err != nil {
		return nil, failed(err)
	}
	info, err := c.user(context.Background())
	if err != nil {
		return nil, failed(err)
	}
	return &User{Email: info.User, Organization: org, Project: client.Project, Orgs: info.Orgs}, nil
}

// SetOrg switches to another organization and its default project. In a
// dry run it does nothing.
func (c *Client) SetOrg(name string) error {
	defer c.ForgetContext()
	if c.DryRun {
		return nil
	}
	client, err := c.api()
	if err != nil {
		return err
	}
	if err := config.SetContextOrganization(client.KubeconfigPath, client.KubeconfigContext, name); err != nil {
		return failed(err)
	}
	return failed(config.SetContextProject(client.KubeconfigPath, client.KubeconfigContext, name))
}

// Login opens the browser to log in and writes the login to the kubeconfig.
// It keeps the current organization when the account still has it.
func (c *Client) Login(ctx context.Context) (*User, error) {
	defer c.ForgetContext()
	if c.DryRun {
		return nil, nil
	}
	apiAddress, issuer, err := parseURLs()
	if err != nil {
		return nil, err
	}
	rules, err := api.LoadingRules()
	if err != nil {
		return nil, err
	}
	command, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("can not find the path of deploio: %w", err)
	}

	token, err := tokenGetter().GetTokenString(ctx, oidcLogin(credentialStorage()))
	if err != nil {
		return nil, failed(err)
	}
	info, err := userInfo(token)
	if err != nil {
		return nil, err
	}
	if len(info.Orgs) == 0 {
		return nil, &Error{fmt.Sprintf("No organization found for %s. Please contact Nine support.", info.User)}
	}
	org := info.Orgs[0]
	if extension, err := config.ReadExtension(rules.GetDefaultFilename(), apiContext); err == nil &&
		slices.Contains(info.Orgs, extension.Organization) {
		org = extension.Organization
	}

	cfg, err := kubeconfig.NewAPIConfig(apiAddress, issuer, command, clientID,
		kubeconfig.WithOrganization(org), kubeconfig.WithStorage(credentialStorage()))
	if err != nil {
		return nil, failed(err)
	}
	quiet := format.NewWriter(io.Discard, io.Discard)
	err = kubeconfig.Login(quiet, cfg, rules.GetDefaultFilename(), info.User, "", kubeconfig.WithProject(org))
	if err != nil {
		return nil, failed(err)
	}
	return &User{Email: info.User, Organization: org, Project: org, Orgs: info.Orgs}, nil
}

// ErrLoggedOut means there was no login to end.
var ErrLoggedOut = errors.New("already logged out")

// Logout ends the session and removes its tokens or client secret.
func (c *Client) Logout(ctx context.Context) error {
	defer c.ForgetContext()
	if c.DryRun {
		return nil
	}
	rules, err := api.LoadingRules()
	if err != nil {
		return err
	}
	args := api.ExecArgs{Command: api.OIDCCmdName, IssuerURL: issuerURL, ClientID: clientID, Storage: credentialStorage()}
	if raw, err := rules.Load(); err == nil {
		if kubeContext, ok := raw.Contexts[apiContext]; ok {
			if auth, ok := raw.AuthInfos[kubeContext.AuthInfo]; ok && auth.Exec != nil {
				if parsed, err := api.ParseExecArgs(auth.Exec.Args); err == nil {
					args = parsed
				}
			}
		}
	}

	if args.Command == api.ClientCredentialsCmdName {
		if args.ClientSecret != "" {
			return failed(kubeconfig.RemoveContext(rules, apiContext))
		}
		err := credentials.ClientSecrets(args.Storage).Delete(ctx, api.ClientSecretKey(args.ClientID, args.TokenURL))
		return loggedOut(err)
	}
	return loggedOut(logoutOIDC(ctx, args.OIDCLogin()))
}

func loggedOut(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrLoggedOut
	}
	return failed(err)
}

func logoutOIDC(ctx context.Context, login api.OIDCLogin) error {
	cache := api.TokenCache{Store: credentials.Tokens(login.Storage)}
	key := api.TokenCacheKey(login.IssuerURL, login.ClientID)
	tokens, err := cache.Find(ctx, key)
	if err != nil {
		return err
	}
	token, err := tokenGetter().GetTokenString(ctx, login)
	if err != nil {
		return err
	}

	form := url.Values{"client_id": {login.ClientID}, "refresh_token": {tokens.RefreshToken}}
	endpoint := strings.Join([]string{login.IssuerURL, "protocol", "openid-connect", "logout"}, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("logout failed with HTTP %d", resp.StatusCode)
	}
	return cache.Delete(ctx, key)
}

// PrintToken prints the token of a login in the format kubectl expects from
// an exec plugin. args are those the login wrote to the kubeconfig, starting
// with "auth". This lets kubectl and nctl use a login made by deploio.
func PrintToken(ctx context.Context, args []string, out io.Writer) error {
	parsed, err := api.ParseExecArgs(args)
	if err != nil {
		return err
	}
	if parsed.Command == api.OIDCCmdName {
		return api.GetToken(ctx, parsed.OIDCLogin(), credentials, out)
	}

	secret := parsed.ClientSecret
	if secret == "" {
		secret = os.Getenv(api.ClientSecretEnv)
	}
	if secret == "" {
		secret, err = api.LookupClientSecret(ctx, credentials.ClientSecrets(parsed.Storage), parsed.ClientID, parsed.TokenURL)
		if err != nil {
			return err
		}
	}
	token, err := (&clientcredentials.Config{
		ClientID: parsed.ClientID, ClientSecret: secret, TokenURL: parsed.TokenURL,
	}).Token(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(&clientauthenticationv1.ExecCredential{
		TypeMeta: metav1.TypeMeta{
			APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
			Kind:       "ExecCredential",
		},
		Status: &clientauthenticationv1.ExecCredentialStatus{
			Token:               token.AccessToken,
			ExpirationTimestamp: &metav1.Time{Time: token.Expiry},
		},
	})
}

func parseURLs() (*url.URL, *url.URL, error) {
	apiAddress, err := url.Parse(apiURL)
	if err != nil {
		return nil, nil, err
	}
	issuer, err := url.Parse(issuerURL)
	return apiAddress, issuer, err
}

func credentialStorage() api.Storage {
	if os.Getenv("NCTL_INSECURE_STORAGE") == "true" {
		return api.StorageFile
	}
	return api.StorageKeyring
}

func oidcLogin(store api.Storage) api.OIDCLogin {
	return api.OIDCLogin{IssuerURL: issuerURL, ClientID: clientID, UsePKCE: true, Storage: store}
}

func tokenGetter() api.TokenGetter { return api.NewTokenGetter(credentials) }

func userInfo(token string) (*api.UserInfo, error) {
	info, err := api.GetUserInfoFromToken(token)
	return info, failed(err)
}
