// Package deploiotest gives tests a Deploio client backed by objects in
// memory instead of the Nine API.
package deploiotest

import (
	"path/filepath"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	apps "github.com/ninech/apis/apps/v1alpha1"
	infrastructure "github.com/ninech/apis/infrastructure/v1alpha1"
	management "github.com/ninech/apis/management/v1alpha1"
	storage "github.com/ninech/apis/storage/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	runtimeclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/renuo/deploio-cli/internal/deploio"
	"github.com/renuo/deploio-cli/internal/nctl/api"
	"github.com/renuo/deploio-cli/internal/nctl/api/config"
)

// The login of the fake client: dev@acme.test in the organizations acme
// (current) and other.
const (
	Org   = "acme"
	Email = "dev@acme.test"
)

// Setup changes the fake API before the client is built.
type Setup struct {
	Objects      []runtimeclient.Object
	Interceptors interceptor.Funcs
	DryRun       bool
}

// Projects returns the projects of the fake organization.
func Projects(names ...string) []runtimeclient.Object {
	objects := []runtimeclient.Object{project(Org, nil)}
	for _, name := range names {
		objects = append(objects, project(name, nil))
	}
	return objects
}

func project(name string, labels map[string]string) *management.Project {
	return &management.Project{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Org, Labels: labels}}
}

// TaggedProject is a project with labels.
func TaggedProject(name string, labels map[string]string) *management.Project {
	return project(name, labels)
}

// New returns a client for the fake organization. It points KUBECONFIG at a
// temporary file for the test.
func New(t testing.TB, setup Setup) *deploio.Client {
	t.Helper()
	scheme, err := api.NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	builder := fake.NewClientBuilder().WithScheme(scheme).WithObjects(setup.Objects...).
		WithInterceptorFuncs(setup.Interceptors)
	for _, obj := range []runtimeclient.Object{
		&apps.Application{}, &apps.Build{}, &apps.Release{}, &management.Project{},
		&storage.Postgres{}, &storage.PostgresDatabase{}, &storage.MySQL{}, &storage.MySQLDatabase{},
		&storage.KeyValueStore{}, &storage.OpenSearch{}, &storage.Bucket{}, &storage.BucketUser{},
		&infrastructure.CloudVirtualMachine{},
	} {
		builder = builder.WithIndex(obj, "metadata.name", func(o runtimeclient.Object) []string {
			return []string{o.GetName()}
		})
	}

	path := kubeconfig(t)
	client := &deploio.Client{
		DryRun: setup.DryRun,
		API: &api.Client{
			Config:            &rest.Config{BearerToken: token(t)},
			WithWatch:         builder.Build(),
			Project:           Org,
			KubeconfigPath:    path,
			KubeconfigContext: "nineapis.ch",
		},
	}
	return client
}

func kubeconfig(t testing.TB) string {
	t.Helper()
	extension, err := config.NewExtension(Org).ToObject()
	if err != nil {
		t.Fatal(err)
	}
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["nineapis.ch"] = &clientcmdapi.Cluster{Server: "https://nineapis.test"}
	cfg.AuthInfos["nineapis.ch"] = &clientcmdapi.AuthInfo{Token: "test"}
	cfg.Contexts["nineapis.ch"] = &clientcmdapi.Context{
		Cluster: "nineapis.ch", AuthInfo: "nineapis.ch", Namespace: Org,
		Extensions: map[string]runtime.Object{config.NctlExtensionContext: extension},
	}
	cfg.CurrentContext = "nineapis.ch"
	path := filepath.Join(t.TempDir(), "config")
	if err := clientcmd.WriteToFile(*cfg, path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	return path
}

func token(t testing.TB) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"email":  Email,
		"groups": []string{"/Customers/" + Org, "/Customers/other"},
	}).SignedString([]byte("test"))
	if err != nil {
		t.Fatal(err)
	}
	return signed
}
