package eso

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	n := Default().Parse("shop-test--orders--ConnectionStrings--DefaultConnection")
	if n.Kind != "app" || n.App != "shop" || n.Env != "test" || *n.Scope != "orders" ||
		*n.DotnetKey != "ConnectionStrings__DefaultConnection" || *n.K8sSecret != "orders-secrets" {
		t.Fatalf("app: %+v", n)
	}
	if n := Default().Parse("shop-test--common--Key"); *n.K8sSecret != "shared-secrets" {
		t.Fatalf("common: %+v", n)
	}
	if n := Default().Parse("platform--otel--postgres--test--password"); n.Kind != "platform" || *n.Scope != "otel" {
		t.Fatalf("platform: %+v", n)
	}
	if n := Default().Parse("random-name"); n.Kind != "other" {
		t.Fatalf("other: %+v", n)
	}
}

func TestBuildAndAppSecret(t *testing.T) {
	for in, want := range map[string]string{"ConnectionStrings:Default": "ConnectionStrings--Default",
		"A__B": "A--B", " -A---B- ": "A--B"} {
		if got := NormalizeKey(in); got != want {
			t.Errorf("NormalizeKey(%q) = %q, want %q", in, got, want)
		}
	}
	got, err := AppSecret("shop", "test", "billing-api", "ConnectionStrings:DefaultConnection")
	if err != nil || got != "shop-test--billing-api--ConnectionStrings--DefaultConnection" {
		t.Fatalf("AppSecret: %q %v", got, err)
	}
	for _, bad := range [][4]string{{"shop-x", "test", "a", "k"}, {"shop", "Test", "a", "k"}, {"shop", "test", "a--b", "k"}, {"shop", "test", "a_b", "k"}} {
		if _, err := AppSecret(bad[0], bad[1], bad[2], bad[3]); err == nil {
			t.Errorf("AppSecret(%v) should fail", bad)
		}
	}
	if _, err := AppSecret("shop", "test", "a", strings.Repeat("k", 130)); err == nil {
		t.Error("too long name should fail")
	}
}
