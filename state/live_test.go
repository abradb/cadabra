package state

import (
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

type fakeProvider struct {
	provider.Provider
	gotSchemas []string
}

func (f *fakeProvider) Introspect(schemaNames []string) (*schema.Schema, error) {
	f.gotSchemas = schemaNames
	return &schema.Schema{Tables: []*schema.Table{{Name: "t"}}}, nil
}

func TestLiveState_IntrospectsTheGivenSchemas(t *testing.T) {
	f := &fakeProvider{}
	got, err := (&LiveState{Provider: f, Schemas: []string{"public", "app"}}).ReadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != 1 || len(f.gotSchemas) != 2 || f.gotSchemas[1] != "app" {
		t.Errorf("tables %+v, schemas %v", got.Tables, f.gotSchemas)
	}
}
