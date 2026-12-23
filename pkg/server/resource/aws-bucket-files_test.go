package resource

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestBucketFilesRemove(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		code    string
		status  int
		wantErr bool
	}{
		{code: "NoSuchBucket", status: http.StatusNotFound, wantErr: false},
		{code: "AccessDenied", status: http.StatusForbidden, wantErr: true},
	} {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", tc.code)
			}))
			defer server.Close()

			client := s3.NewFromConfig(aws.Config{
				Region:       "us-east-1",
				BaseEndpoint: aws.String(server.URL),
				Credentials:  aws.AnonymousCredentials{},
			})
			r := &BucketFiles{&AwsResource{context: context.Background()}}

			err := r.remove(client, "assets", []BucketFile{{Key: "index.html"}})
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
