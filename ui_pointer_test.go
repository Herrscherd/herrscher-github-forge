package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

var (
	errPointerUnresolved = errors.New("ui pointer resolves in no value the verb emits")
	errNoSample          = errors.New("ui binding has no emitted value to check its pointers against")
)

const connectionListingSample = `[{"name":"bravo","kind":"linked","folders":["Projets"],"default":"read","agents":{"agent-a":"write"}},{"name":"alpha","kind":"github","default":"none"}]`

func listingValues(t *testing.T) map[string]any {
	t.Helper()
	var rows []any
	if err := json.Unmarshal([]byte(connectionListingSample), &rows); err != nil {
		t.Fatal(err)
	}
	return map[string]any{strings.Join(connectionListVerb(), " "): rows}
}

func resolvePointer(value any, pointer string) error {
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, segment := range strings.Split(pointer[1:], "/") {
		key := unescape.Replace(segment)
		switch node := value.(type) {
		case map[string]any:
			next, found := node[key]
			if !found {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = next
		case []any:
			index, isIndex := arrayIndex(key, len(node))
			if !isIndex {
				return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
			}
			value = node[index]
		default:
			return fmt.Errorf("%q: %w", pointer, errPointerUnresolved)
		}
	}
	return nil
}

func arrayIndex(segment string, length int) (int, bool) {
	if segment != "0" && (segment == "" || segment[0] == '0' || strings.Trim(segment, "0123456789") != "") {
		return 0, false
	}
	index, err := strconv.Atoi(segment)
	return index, err == nil && index < length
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

func TestTheDeclaredPointersResolveInTheListingSample(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPointers(bundle, listingValues(t)); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeclaredPointersRefuseAWrongKey(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contracts.UIDeclaration)
	}{
		{name: "name read under another case", mutate: func(d *contracts.UIDeclaration) { cardFields(d)[0].Path = "/Name" }},
		{name: "name read under a key the listing does not emit", mutate: func(d *contracts.UIDeclaration) { cardFields(d)[0].Path = "/title" }},
	}
	emitted := listingValues(t)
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

func TestResolvePointerDescendsIntoArrays(t *testing.T) {
	var rows []any
	if err := json.Unmarshal([]byte(connectionListingSample), &rows); err != nil {
		t.Fatal(err)
	}
	if err := resolvePointer(rows[0], "/folders/0"); err != nil {
		t.Fatalf("/folders/0 does not resolve on the operator entry: %v", err)
	}
	for _, pointer := range []string{"/folders/1", "/folders/00", "/folders/-1", "/folders/x"} {
		if err := resolvePointer(rows[0], pointer); !errors.Is(err, errPointerUnresolved) {
			t.Fatalf("%s got %v, want %v", pointer, err, errPointerUnresolved)
		}
	}
	if err := resolvePointer(rows[1], "/folders/0"); !errors.Is(err, errPointerUnresolved) {
		t.Fatalf("/folders/0 on the minimal entry got %v, want %v", err, errPointerUnresolved)
	}
}
