package config

import (
	"strings"
	"testing"
)

const consoleRepoYAML = "repos:\n  - name: one\n    slug: example-org/service-api\n    git_url: https://github.com/example-org/service-api.git\n"

func consoleYAML(webhook bool, console string) string {
	w := ""
	if webhook {
		w = "  webhook: true\n"
	}
	return minimalHostYAML() + w + "  console:\n" + console + consoleRepoYAML
}

func TestHostConsoleConfigIsCheckedAtLoad(t *testing.T) {
	ok := "    enabled: true\n    environment: staging\n    public_url: https://code-review.example.com\n"
	for name, tc := range map[string]struct {
		webhook bool
		body    string
		field   string
	}{
		"valid":                {true, ok + "    password: true\n    password_role: operator\n", ""},
		"off needs nothing":    {false, "    enabled: false\n    environment: mars\n", ""},
		"local over http":      {true, "    enabled: true\n    environment: local\n    public_url: http://localhost:8080\n", ""},
		"on without webhook":   {false, ok, ""},
		"unknown environment":  {true, "    enabled: true\n    environment: qa\n    public_url: https://x.example.com\n", "host.console.environment"},
		"http outside local":   {true, "    enabled: true\n    environment: staging\n    public_url: http://x.example.com\n", "host.console.public_url"},
		"a path":               {true, "    enabled: true\n    environment: staging\n    public_url: https://x.example.com/console\n", "host.console.public_url"},
		"no host":              {true, "    enabled: true\n    environment: staging\n    public_url: https://\n", "host.console.public_url"},
		"password in prod":     {true, "    enabled: true\n    environment: prod\n    public_url: https://x.example.com\n    password: true\n", "host.console.password"},
		"unknown role":         {true, ok + "    owners_role: root\n", "host.console.owners_role"},
		"team without its org": {true, ok + "    team: reviewers\n", "host.console.org"},
		"password user":        {true, ok + "    password: true\n    password_user: ui-check.bot_1\n", ""},
		"password user spaces": {true, ok + "    password: true\n    password_user: ui check\n", "host.console.password_user"},
		"password user long":   {true, ok + "    password: true\n    password_user: " + strings.Repeat("a", 65) + "\n", "host.console.password_user"},
		"one trusted proxy":    {true, ok + "    trusted_proxy_hops: 1\n", ""},
		"negative proxy hops":  {true, ok + "    trusted_proxy_hops: -1\n", "host.console.trusted_proxy_hops"},
		"too many proxy hops":  {true, ok + "    trusted_proxy_hops: 5\n", "host.console.trusted_proxy_hops"},
	} {
		err := loadHostErr(writeHostConfig(t, consoleYAML(tc.webhook, tc.body)))
		if tc.field == "" && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if tc.field != "" && (err == nil || !isConfigInvalid(err) || !strings.Contains(err.Error(), tc.field)) {
			t.Errorf("%s: err = %v, want %s", name, err, tc.field)
		}
	}
}

func TestHostConsolePasswordIsNeverOnInProd(t *testing.T) {
	yes := true
	c := HostConsole{Enabled: &yes, Environment: "prod", Password: &yes}
	if c.PasswordOn() {
		t.Fatal("password on in prod")
	}
	c.Environment = "staging"
	if !c.PasswordOn() {
		t.Fatal("password off in staging")
	}
}
