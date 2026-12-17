package config

import (
	"strings"
	"testing"
)

// A password inside a URL value is hidden; the rest of the URL stays.
func TestRedactURLPassword(t *testing.T) {
	got := Redact("spring.data.redis.url", "redis://user:hunter2@host:6379/0")
	if strings.Contains(got, "hunter2") || !strings.Contains(got, "host:6379") {
		t.Errorf("Redact = %q", got)
	}
	if got := Redact("spring.data.redis.url", "redis://host:6379"); got != "redis://host:6379" {
		t.Errorf("a URL without a password changed: %q", got)
	}
	if got := Redact("skin.title", "plain"); got != "plain" {
		t.Errorf("plain value changed: %q", got)
	}
}
