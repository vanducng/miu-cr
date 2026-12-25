package config

// ProviderRoute is one resolved way to reach a model: endpoint, model and key.
// It lives in memory only; never log or persist it.
type ProviderRoute struct {
	// Name is "config:<provider>" or "account:<id>".
	Name      string
	Kind      Kind
	BaseURL   string
	Model     string
	Auth      string
	APIKey    string
	AuthToken string
}
