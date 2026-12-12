package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

var (
	errPointerUnresolved = errors.New("ui pointer resolves in no value the verb emits")
	errNoSample          = errors.New("ui binding has no emitted value to check its pointers against")
)

type connectionListing struct {
	Name    string   `json:"name"`
	Folders []string `json:"folders,omitempty"`
}

func emittedValues(t *testing.T) map[string]any {
	t.Helper()
	listing := []connectionListing{{Name: "main", Folders: []string{"example/repo"}}}
	data, err := json.Marshal(listing)
	if err != nil {
		t.Fatal(err)
	}
	var rows []any
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return map[string]any{strings.Join(connectionListVerb(), " "): rows}
}

func resolvePointer(value any, pointer string) error {
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, segment := range strings.Split(pointer[1:], "/") {
		object, isObject := value.(map[string]any)
		if !isObject {
			return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
		}
		next, found := object[unescape.Replace(segment)]
		if !found {
			return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
		}
		value = next
	}
	return nil
}

func checkBlock(block *contracts.UIBlock, row any, emitted map[string]any) error {
	if block.Bind == nil {
		return checkChildren(block, row, emitted)
	}
	rows, isRows := emitted[strings.Join(block.Bind.Verb, " ")].([]any)
	if !isRows || len(rows) == 0 {
		return fmt.Errorf("%q: %w", block.Bind.Verb, errNoSample)
	}
	for _, item := range rows {
		if err := checkChildren(block, item, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkChildren(block *contracts.UIBlock, row any, emitted map[string]any) error {
	for _, field := range block.Fields {
		if err := resolvePointer(row, field.Path); err != nil {
			return fmt.Errorf("field %q: %w", field.Path, err)
		}
	}
	for index := range block.Children {
		if err := checkBlock(&block.Children[index], row, emitted); err != nil {
			return err
		}
	}
	return nil
}

func checkPointers(bundle contracts.UIBundle, emitted map[string]any) error {
	for index := range bundle.Declaration.Views {
		view := &bundle.Declaration.Views[index]
		if err := checkBlock(&view.Root, nil, emitted); err != nil {
			return fmt.Errorf("view %s: %w", view.ID, err)
		}
	}
	return nil
}

func TestTheDeclaredPointersResolveInWhatTheListingEmits(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPointers(bundle, emittedValues(t)); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeclaredPointersRefuseAWrongKey(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contracts.UIDeclaration)
	}{
		{name: "name read under another case", mutate: func(d *contracts.UIDeclaration) { cardFields(d)[0].Path = "/Name" }},
		{name: "folders read under another case", mutate: func(d *contracts.UIDeclaration) { cardFields(d)[1].Path = "/Folders" }},
		{name: "folders read under a key the listing does not emit", mutate: func(d *contracts.UIDeclaration) { cardFields(d)[1].Path = "/repositories" }},
	}
	emitted := emittedValues(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := pluginDeclaration()
			plugin.UI = uiFilesWith(t, tc.mutate)
			bundle, err := loadInterface(plugin)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkPointers(bundle, emitted); !errors.Is(err, errPointerUnresolved) {
				t.Fatalf("got %v, want %v", err, errPointerUnresolved)
			}
		})
	}
}
