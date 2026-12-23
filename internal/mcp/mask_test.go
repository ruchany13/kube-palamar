package mcp

import (
	"slices"
	"strings"
	"testing"
)

func TestMaskLines(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"plain lines stay", "+  replicas: 3\n   image: acme/web:1.2\n", "+  replicas: 3\n   image: acme/web:1.2\n"},
		{"key and value", "-  DB_PASSWORD: a b c\n+  apiKey: \"x\"", "-  DB_PASSWORD: [masked]\n+  apiKey: [masked]"},
		{"json", `+  {"clientSecret": "x", "n": 1}`, `+  {"clientSecret": [masked]`},
		{"env entry, old and new value", "   - name: SMTP_TOKEN\n-    value: a\n+    value: b\n   - name: LEVEL\n     value: debug",
			"   - name: SMTP_TOKEN\n-    value: [masked]\n+    value: [masked]\n   - name: LEVEL\n     value: debug"},
		{"url", "+  url: postgres://app:pw@db:5432/shop", "+  url: postgres://[masked]@db:5432/shop"},
		{"flag", "+  - --db-password hunter --level info", "+  - --db-password [masked] --level info"},
		{"block", "+  connectionString: |\n+    Host=db\n+\n+    User=app\n+  level: info",
			"+  connectionString: [masked]\n+    [masked]\n+\n+    [masked]\n+  level: info"},
		{"env block", "+  - name: APP_SECRET\n+    value: |-\n+      abc\n+  - name: LEVEL",
			"+  - name: APP_SECRET\n+    value: [masked]\n+      [masked]\n+  - name: LEVEL"},
		{"private key", "+  tls: |\n+    -----BEGIN PRIVATE KEY-----\n+    abc\n+    -----END PRIVATE KEY-----\n+  level: info",
			"+  tls: |\n+    [masked]\n+    [masked]\n+    [masked]\n+  level: info"},
	} {
		in := strings.Split(c.in, "\n")
		if got := maskLines(in); !slices.Equal(got, strings.Split(c.want, "\n")) {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, strings.Join(got, "\n"), c.want)
		}
	}
}
