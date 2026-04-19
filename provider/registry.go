package provider

import "fmt"

var registry = map[string]func() Provider{}

// Register adds a provider factory to the registry.
func Register(name string, factory func() Provider) {
	registry[name] = factory
}

// Get returns a new instance of the named provider.
func Get(name string) (Provider, error) {
	factory, ok := registry[name]
	if !ok {
		available := make([]string, 0, len(registry))
		for k := range registry {
			available = append(available, k)
		}
		return nil, fmt.Errorf("unknown provider: %q (available: %v)", name, available)
	}
	return factory(), nil
}
