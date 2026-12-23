package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	_ "unsafe"

	cloudflare "github.com/cloudflare/cloudflare-go"
	"github.com/sst/sst/v3/internal/util"
)

type CloudflareProvider struct {
	api              *cloudflare.API
	identifier       *cloudflare.ResourceContainer
	defaultAccountId string
}

var ErrCloudflareMissingAccount = fmt.Errorf("missing account")

func (c *CloudflareProvider) Env() (map[string]string, error) {
	return map[string]string{
		"CLOUDFLARE_DEFAULT_ACCOUNT_ID": c.defaultAccountId,
	}, nil
}

func (c *CloudflareProvider) Init(app, stage string, args map[string]interface{}) error {
	apiToken := os.Getenv("CLOUDFLARE_API_TOKEN")
	apiKey := os.Getenv("CLOUDFLARE_API_KEY")
	email := os.Getenv("CLOUDFLARE_EMAIL")
	if args["apiToken"] != nil {
		apiToken = args["apiToken"].(string)
	}
	if args["apiKey"] != nil {
		apiKey = args["apiKey"].(string)
	}
	if args["email"] != nil {
		email = args["email"].(string)
	}
	var api *cloudflare.API
	if apiToken != "" {
		api, _ = cloudflare.NewWithAPIToken(apiToken)
	}
	if apiKey != "" && email != "" {
		api, _ = cloudflare.New(apiKey, email)
	}
	if api == nil {
		return util.NewReadableError(nil, "Cloudflare API not initialized. Please provide CLOUDFLARE_API_TOKEN or CLOUDFLARE_API_KEY and CLOUDFLARE_EMAIL environment variables or in the provider section of the project configuration file.")
	}
	c.api = api
	accountID := os.Getenv("CLOUDFLARE_DEFAULT_ACCOUNT_ID")
	if accountID == "" {
		accounts, _, err := c.api.Accounts(context.Background(), cloudflare.AccountsListParams{})
		if err != nil {
			return err
		}
		if len(accounts) == 0 {
			return ErrCloudflareMissingAccount
		}
		accountID = accounts[0].ID
	}
	c.defaultAccountId = accountID
	c.identifier = cloudflare.AccountIdentifier(accountID)
	slog.Info("cloudflare account selected", "account", accountID)
	return nil
}

func (c CloudflareProvider) Api() *cloudflare.API {
	return c.api
}

type CloudflareHome struct {
	sync.Mutex
	provider  *CloudflareProvider
	bootstrap *bootstrap
	compress  bool
}

func NewCloudflareHome(provider *CloudflareProvider, compress bool) *CloudflareHome {
	return &CloudflareHome{
		provider: provider,
		compress: compress,
	}
}

type bootstrap struct {
	State string `json:"state"`
}

func (c *CloudflareHome) cleanup(key, app, stage string) error {
	return nil
}

func (c *CloudflareHome) Bootstrap() error {
	ctx := context.Background()
	buckets, err := c.provider.api.ListR2Buckets(ctx, c.provider.identifier, cloudflare.ListR2BucketsParams{
		Name: "sst-state",
	})
	if err != nil {
		return err
	}
	for _, bucket := range buckets {
		if bucket.Name == "sst-state" {
			slog.Info("found existing bucket", "bucket", bucket.Name)
			c.bootstrap = &bootstrap{
				State: bucket.Name,
			}
		}
	}

	if c.bootstrap == nil {
		slog.Info("creating new bucket", "bucket", "sst-state")
		_, err = c.provider.api.CreateR2Bucket(ctx, c.provider.identifier, cloudflare.CreateR2BucketParameters{
			Name: "sst-state",
		})
		if err != nil {
			return err
		}
		c.bootstrap = &bootstrap{
			State: "sst-state",
		}
	}

	return nil
}

//go:linkname makeRequestContext github.com/cloudflare/cloudflare-go.(*API).makeRequestContext
func makeRequestContext(*cloudflare.API, context.Context, string, string, interface{}) ([]byte, error)

func (c *CloudflareHome) putData(kind, app, stage string, data io.Reader) error {
	c.Lock()
	defer c.Unlock()
	path := filepath.Join(kind, app, stage)
	if c.compress {
		encoded, err := gzipEncode(data)
		if err != nil {
			return err
		}
		data = encoded
	}
	_, err := makeRequestContext(c.provider.api, context.Background(), http.MethodPut, "/accounts/"+c.provider.identifier.Identifier+"/r2/buckets/"+c.bootstrap.State+"/objects/"+path, data)
	if err != nil {
		return err
	}
	return nil
}

func (c *CloudflareHome) getData(kind, app, stage string) (io.Reader, error) {
	c.Lock()
	defer c.Unlock()
	path := filepath.Join(kind, app, stage)
	data, err := makeRequestContext(c.provider.api, context.Background(), http.MethodGet, "/accounts/"+c.provider.identifier.Identifier+"/r2/buckets/"+c.bootstrap.State+"/objects/"+path, nil)
	if err != nil {
		if err.Error() == "The specified key does not exist. (10007)" {
			return nil, nil
		}
		return nil, err
	}
	return gzipDecode(bytes.NewReader(data))
}

func (c *CloudflareHome) removeData(kind, app, stage string) error {
	c.Lock()
	defer c.Unlock()
	path := filepath.Join(kind, app, stage)
	_, err := makeRequestContext(c.provider.api, context.Background(), http.MethodDelete, "/accounts/"+c.provider.identifier.Identifier+"/r2/buckets/"+c.bootstrap.State+"/objects/"+path, nil)
	if err != nil {
		return err
	}
	return nil
}

func (c *CloudflareHome) listObjects(prefix string) ([]string, error) {
	type r2Object struct {
		Key string `json:"key"`
	}
	type r2Response struct {
		Result []r2Object `json:"result"`
		Info   struct {
			Cursor      string `json:"cursor"`
			IsTruncated bool   `json:"is_truncated"`
		} `json:"result_info"`
	}

	c.Lock()
	defer c.Unlock()

	var keys []string
	cursor := ""
	for {
		query := url.Values{"prefix": []string{prefix}, "per_page": []string{"1000"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		listPath := "/accounts/" + c.provider.identifier.Identifier + "/r2/buckets/" + c.bootstrap.State + "/objects?" + query.Encode()
		data, err := makeRequestContext(c.provider.api, context.Background(), http.MethodGet, listPath, nil)
		if err != nil {
			return nil, err
		}
		var response r2Response
		if err := json.Unmarshal(data, &response); err != nil {
			return nil, err
		}
		for _, object := range response.Result {
			keys = append(keys, object.Key)
		}
		if !response.Info.IsTruncated || response.Info.Cursor == "" {
			break
		}
		cursor = response.Info.Cursor
	}
	return keys, nil
}

func (c *CloudflareHome) prune(app, stage string, retention int) error {
	prefix := filepath.Join("snapshot", app, stage) + "/"
	keys, err := c.listObjects(prefix)
	if err != nil {
		return err
	}
	stale := map[string]struct{}{}
	for _, updateID := range staleUpdateIDs(keys, retention) {
		stale[updateID] = struct{}{}
	}
	if len(stale) == 0 {
		return nil
	}
	for _, kind := range historyKinds {
		keys, err := c.listObjects(filepath.Join(kind, app, stage) + "/")
		if err != nil {
			return err
		}
		for _, key := range keys {
			updateID, ok := updateIDFromKey(key)
			if _, isStale := stale[updateID]; !ok || !isStale {
				continue
			}
			if err := c.removeData(kind, app, filepath.Join(stage, updateID)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *CloudflareHome) purge(app, stage string) error {
	// Single-file keys.
	for _, key := range []string{"app", "secret"} {
		if err := c.removeData(key, app, stage); err != nil {
			return err
		}
	}
	// Folder-style keys: list under the prefix and delete each object.
	for _, key := range []string{"update", "summary", "eventlog", "snapshot"} {
		if err := c.purgePrefix(filepath.Join(key, app, stage) + "/"); err != nil {
			return err
		}
	}
	return nil
}

func (c *CloudflareHome) purgePrefix(prefix string) error {
	keys, err := c.listObjects(prefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		c.Lock()
		_, err := makeRequestContext(c.provider.api, context.Background(), http.MethodDelete, "/accounts/"+c.provider.identifier.Identifier+"/r2/buckets/"+c.bootstrap.State+"/objects/"+key, nil)
		c.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *CloudflareHome) removePassphrase(app, stage string) error {
	return c.removeData("passphrase", app, stage)
}

// these should go into secrets manager once it's out of beta
func (c *CloudflareHome) setPassphrase(app, stage string, passphrase string) error {
	return c.putData("passphrase", app, stage, bytes.NewReader([]byte(passphrase)))
}

func (c *CloudflareHome) getPassphrase(app, stage string) (string, error) {
	data, err := c.getData("passphrase", app, stage)
	if err != nil {
		return "", err
	}
	if data == nil {
		return "", nil
	}
	read, err := io.ReadAll(data)
	if err != nil {
		return "", err
	}
	return string(read), nil
}

func (c *CloudflareHome) listStages(app string) ([]string, error) {
	type r2Object struct {
		Key string `json:"key"`
	}

	type r2Response struct {
		Success  bool       `json:"success"`
		Errors   []string   `json:"errors"`
		Messages []string   `json:"messages"`
		Result   []r2Object `json:"result"`
	}

	path := "/accounts/" + c.provider.identifier.Identifier + "/r2/buckets/" + c.bootstrap.State + "/objects?prefix=" + filepath.Join("app", app) + "/"

	data, err := makeRequestContext(c.provider.api, context.Background(), http.MethodGet, path, nil)

	if err != nil {
		return nil, err
	}

	var response r2Response
	err = json.Unmarshal(data, &response)
	if err != nil {
		return nil, err
	}

	stages := []string{}

	for _, obj := range response.Result {
		segments := strings.Split(obj.Key, "/")
		stageName := segments[len(segments)-1]
		if hasResources(c, app, stageName) {
			stages = append(stages, stageName)
		}
	}

	return stages, nil
}

func (c *CloudflareHome) info() (util.KeyValuePairs[string], error) {
	return util.KeyValuePairs[string]{
		{Key: "Provider", Value: "Cloudflare"},
		{Key: "Account", Value: c.provider.identifier.Identifier},
	}, nil
}
