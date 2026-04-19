package provider

// DBMetadata describes a database provider's capabilities and supported types.
type DBMetadata struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Source       string            `json:"source"`
	Capabilities map[string]bool   `json:"capabilities"`
	Types        []string          `json:"types"`
}
