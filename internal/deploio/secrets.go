package deploio

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"

	"github.com/crossplane/crossplane-runtime/pkg/resource"
	apps "github.com/ninech/apis/apps/v1alpha1"
	storage "github.com/ninech/apis/storage/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"
)

// ErrNoBasicAuth means Deploio has not created a user and password for the app.
var ErrNoBasicAuth = errors.New("this app has no basic auth user and password")

// BasicAuth returns the user and password that Deploio created for an app.
func (c *Client) BasicAuth(project, name string) (user, password string, err error) {
	client, err := c.in(project)
	if err != nil {
		return "", "", err
	}
	ctx := context.Background()
	app := &apps.Application{}
	if err := client.GetObject(ctx, name, app); err != nil {
		return "", "", failed(err)
	}
	reference := app.Status.AtProvider.BasicAuthSecret
	if reference == nil {
		return "", "", ErrNoBasicAuth
	}
	secret := &corev1.Secret{}
	if err := client.Get(ctx, types.NamespacedName{Namespace: project, Name: reference.Name}, secret); err != nil {
		return "", "", failed(err)
	}
	return string(secret.Data["basicAuthUsername"]), string(secret.Data["basicAuthPassword"]), nil
}

// secret returns the connection secret of a service.
func (c *Client) secret(name, project, resourceName string) (map[string]string, error) {
	client, err := c.in(project)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	list := kinds[name].list()
	err = client.List(ctx, list,
		runtimeclient.InNamespace(project), runtimeclient.MatchingFields{"metadata.name": resourceName})
	if err != nil {
		return nil, err
	}
	items, err := extract(list)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s %q was not found", name, resourceName)
	}
	managed, ok := items[0].(resource.Managed)
	if !ok {
		return nil, fmt.Errorf("%s has no connection secret", name)
	}
	data, err := client.ConnectionSecretData(ctx, managed)
	if err != nil {
		return nil, err
	}
	secret := make(map[string]string, len(data))
	for key, value := range data {
		secret[key] = string(value)
	}
	return secret, nil
}

// GetServiceConnectionString returns "" when it cannot be built.
func (c *Client) GetServiceConnectionString(name, resourceName, project string) string {
	if name == "cloudvm" {
		return ""
	}
	service := c.GetService(name, resourceName, project)
	if service == nil {
		return ""
	}
	if name == "bucket" {
		return Str(service, "status", "atProvider", "publicURL")
	}
	user, password, ok := c.login(name, project, resourceName)
	if !ok {
		return ""
	}
	fqdn := Str(service, "status", "atProvider", "fqdn")
	switch name {
	case "postgres":
		return connectionURI("postgresql", fqdn, "5432", user, password, "postgres", "sslmode=require")
	case "postgresdatabases":
		return connectionURI("postgresql", fqdn, "5432", user, password, user, "sslmode=require")
	case "mysql":
		return connectionURI("mysql", fqdn, "3306", user, password, "", "ssl-mode=REQUIRED")
	case "mysqldatabases":
		return connectionURI("mysql", fqdn, "3306", user, password, user, "ssl-mode=REQUIRED")
	case "keyvaluestore":
		if fqdn == "" {
			return ""
		}
		return fmt.Sprintf("rediss://:%s@%s:6379", password, fqdn)
	case "opensearch":
		hosts := Strings(service, "status", "atProvider", "hosts")
		if len(hosts) == 0 {
			return ""
		}
		return fmt.Sprintf("https://%s:%s@%s", user, password, hosts[0])
	}
	return ""
}

// login returns the only user of a service and its password.
func (c *Client) login(name, project, resourceName string) (user, password string, ok bool) {
	secret, err := c.secret(name, project, resourceName)
	if err != nil || len(secret) != 1 {
		return "", "", false
	}
	for user, password := range secret {
		return user, password, true
	}
	return "", "", false
}

func connectionURI(scheme, fqdn, port, user, password, database, query string) string {
	if fqdn == "" {
		return ""
	}
	uri := url.URL{
		Scheme:   scheme,
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(fqdn, port),
		Path:     database,
		RawQuery: query,
	}
	return uri.String()
}

func (c *Client) GetBucketUserAccessKey(name, project string) (string, error) {
	return c.bucketUserKey(name, project, storage.BucketUserCredentialAccessKey)
}

func (c *Client) GetBucketUserSecretKey(name, project string) (string, error) {
	return c.bucketUserKey(name, project, storage.BucketUserCredentialSecretKey)
}

func (c *Client) bucketUserKey(name, project, key string) (string, error) {
	secret, err := c.secret("bucketuser", project, name)
	return secret[key], failed(err)
}
