package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestAwsListStagesIgnoresAppsSharingAPrefix(t *testing.T) {
	t.Parallel()

	objects := map[string]string{
		"app/foo/a.json":     `{"version":3,"checkpoint":{"latest":{"resources":[{"urn":"urn:pulumi:a::foo::pulumi:pulumi:Stack::foo-a","type":"pulumi:pulumi:Stack"}]}}}`,
		"app/foo-bar/b.json": `{"version":3,"checkpoint":{"latest":{"resources":[]}}}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/state")
		key = strings.TrimPrefix(key, "/")
		if key == "" {
			fmt.Fprint(w, "<ListBucketResult>")
			for name := range objects {
				if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
					fmt.Fprintf(w, "<Contents><Key>%s</Key></Contents>", name)
				}
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}
		body, ok := objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}
		fmt.Fprint(w, body)
	}))
	defer server.Close()

	provider := NewAwsProvider()
	provider.config = aws.Config{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(server.URL),
		Credentials:  aws.AnonymousCredentials{},
	}
	provider.bootstrapCache["us-east-1"] = &AwsBootstrapData{State: "state"}

	got, err := NewAwsHome(provider, false).listStages("foo")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}
