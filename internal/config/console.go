package config

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// HostConsole configures the admin console the api role serves under /console.
// Secrets never live here: the session key, the GitHub OAuth client and the
// non-prod password come from the environment (see the Console* env names).
type HostConsole struct {
	Enabled *bool `yaml:"enabled" json:"enabled,omitempty"`
	// Environment is local, staging or prod. Prod refuses the password sign-in.
	Environment string `yaml:"environment" json:"environment,omitempty"`
	// PublicURL is the scheme and host people reach the console on; the
	// GitHub callback and cookie Secure flag derive from it.
	PublicURL string `yaml:"public_url" json:"public_url,omitempty"`
	// Org is the GitHub organization whose owners, and Team whose members, may
	// sign in with OwnersRole and TeamRole.
	Org        string `yaml:"org" json:"org,omitempty"`
	Team       string `yaml:"team" json:"team,omitempty"`
	OwnersRole string `yaml:"owners_role" json:"owners_role,omitempty"`
	TeamRole   string `yaml:"team_role" json:"team_role,omitempty"`
	// GitHub turns on the GitHub sign-in (the App's user authorization).
	GitHub *bool `yaml:"github" json:"github,omitempty"`
	// Password turns on the non-prod password sign-in for agent UI checks.
	Password     *bool  `yaml:"password" json:"password,omitempty"`
	PasswordUser string `yaml:"password_user" json:"password_user,omitempty"`
	PasswordRole string `yaml:"password_role" json:"password_role,omitempty"`
	// TrustedProxyHops is how many proxies in front of the api append to
	// X-Forwarded-For; the sign-in limiter takes the client address that many
	// entries from the right. Zero uses the connection's address.
	TrustedProxyHops int `yaml:"trusted_proxy_hops" json:"trusted_proxy_hops,omitempty"`
}

// Console secrets are environment variables. They never live in host YAML.
const (
	ConsoleSessionKeyEnv         = "MIUCR_CONSOLE_SESSION_KEY"
	ConsolePasswordEnv           = "MIUCR_CONSOLE_PASSWORD"
	ConsoleGithubClientIDEnv     = "MIUCR_GITHUB_OAUTH_CLIENT_ID"
	ConsoleGithubClientSecretEnv = "MIUCR_GITHUB_OAUTH_CLIENT_SECRET"
)

// Console roles, most to least power. RoleNone grants no sign-in.
const (
	ConsoleRoleAdmin    = "admin"
	ConsoleRoleOperator = "operator"
	ConsoleRoleMember   = "member"
	ConsoleRoleNone     = "none"
)

const maxProxyHops = 4

var consoleEnvironments = []string{"local", "staging", "prod"}

// consoleUserName matches the password user the session and audit tables accept.
var consoleUserName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// On reports whether the console is enabled.
func (c HostConsole) On() bool { return c.Enabled != nil && *c.Enabled }

// GitHubOn reports whether the GitHub sign-in is enabled.
func (c HostConsole) GitHubOn() bool { return c.On() && c.GitHub != nil && *c.GitHub }

// PasswordOn reports whether the password sign-in is enabled. It is never on in prod.
func (c HostConsole) PasswordOn() bool {
	return c.On() && c.Password != nil && *c.Password && c.Environment != "prod"
}

// RoleFor returns the configured role, or the fallback when unset.
func RoleFor(configured, fallback string) string {
	if r := strings.TrimSpace(configured); r != "" {
		return r
	}
	return fallback
}

func validateConsole(path string, cfg HostConfig) error {
	c := cfg.Host.Console
	if !c.On() {
		return nil
	}
	if !slices.Contains(consoleEnvironments, c.Environment) {
		return invalidHost(path, "host.console.environment", c.Environment, "local|staging|prod")
	}
	u, err := url.Parse(c.PublicURL)
	local := c.Environment == "local" && u != nil && u.Scheme == "http"
	if err != nil || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || (u.Scheme != "https" && !local) {
		return invalidHost(path, "host.console.public_url", c.PublicURL, "an https origin such as https://code-review.example.com (http only for local)")
	}
	if c.Password != nil && *c.Password && c.Environment == "prod" {
		return invalidHost(path, "host.console.password", "true", "false in prod: the password sign-in is for non-prod agent checks only")
	}
	for field, role := range map[string]string{"owners_role": c.OwnersRole, "team_role": c.TeamRole, "password_role": c.PasswordRole} {
		if role != "" && !slices.Contains([]string{ConsoleRoleAdmin, ConsoleRoleOperator, ConsoleRoleMember, ConsoleRoleNone}, role) {
			return invalidHost(path, "host.console."+field, role, "admin|operator|member|none")
		}
	}
	if c.PasswordUser != "" && !consoleUserName.MatchString(c.PasswordUser) {
		return invalidHost(path, "host.console.password_user", c.PasswordUser, "1 to 64 letters, digits, '.', '_' or '-'")
	}
	if c.TrustedProxyHops < 0 || c.TrustedProxyHops > maxProxyHops {
		return invalidHost(path, "host.console.trusted_proxy_hops", strconv.Itoa(c.TrustedProxyHops), "0 to 4")
	}
	if c.Team != "" && c.Org == "" {
		return invalidHost(path, "host.console.org", "", "the organization that owns host.console.team")
	}
	return nil
}
