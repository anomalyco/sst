package appsync

import (
	"strings"
	"testing"
)

func TestProxyParseErrorLeavesPasswordOut(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	t.Setenv("HTTPS_PROXY", "http://user:secret@proxy.example.invalid:31 28")
	_, err := getProxyURL(true)
	if err == nil {
		t.Fatal("expected an error for an invalid port")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("parse error keeps the password: %s", err)
	}
}
