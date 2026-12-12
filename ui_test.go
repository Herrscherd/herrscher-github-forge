package github

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const connectionsEverySeconds = 300

func connectionListVerb() []string {
	return []string{"github", "list"}
}

func loadInterface(plugin contracts.Plugin) (contracts.UIBundle, error) {
	bundle, err := contracts.LoadUI(&plugin)
	if err != nil {
		return contracts.UIBundle{}, err
	}
	if err := bundle.CheckVerbs(interfaceVerbs(), nil); err != nil {
		return contracts.UIBundle{}, err
	}
	return bundle, nil
}

func decodeDeclaration(files fs.FS) (contracts.UIDeclaration, error) {
	data, err := fs.ReadFile(files, contracts.UIDeclarationFile)
	if err != nil {
		return contracts.UIDeclaration{}, err
	}
	var declaration contracts.UIDeclaration
	if err := json.Unmarshal(data, &declaration); err != nil {
		return contracts.UIDeclaration{}, err
	}
	return declaration, nil
}

func uiFilesWith(t *testing.T, mutate func(*contracts.UIDeclaration)) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(uiRoot{}, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(uiRoot{}, name)
		if err != nil {
			return err
		}
		files[name] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	declaration, err := decodeDeclaration(uiRoot{})
	if err != nil {
		t.Fatal(err)
	}
	mutate(&declaration)
	data, err := json.Marshal(declaration)
	if err != nil {
		t.Fatal(err)
	}
	files[contracts.UIDeclarationFile] = &fstest.MapFile{Data: data}
	return files
}

func listBindings(block *contracts.UIBlock) []*contracts.UIBinding {
	var found []*contracts.UIBinding
	if block.Type == contracts.BlockList && block.Bind != nil {
		found = append(found, block.Bind)
	}
	for index := range block.Children {
		found = append(found, listBindings(&block.Children[index])...)
	}
	return found
}

func connectionCard(declaration *contracts.UIDeclaration) *contracts.UIBlock {
	return &declaration.Views[0].Root.Children[0]
}

func cardFields(declaration *contracts.UIDeclaration) []contracts.UIField {
	return connectionCard(declaration).Children[0].Fields
}

func TestTheInterfaceLoadsAndItsVerbsAreDeclared(t *testing.T) {
	plugin := pluginDeclaration()
	if err := contracts.ValidateUI(&plugin); err != nil {
		t.Fatal(err)
	}
	if _, err := loadInterface(plugin); err != nil {
		t.Fatal(err)
	}
}

func TestEveryListRereadsOnItsPeriod(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	bindings := 0
	for index := range bundle.Declaration.Views {
		for _, binding := range listBindings(&bundle.Declaration.Views[index].Root) {
			bindings++
			if !slices.Equal(binding.Verb, connectionListVerb()) {
				t.Fatalf("list reads %v, want %v", binding.Verb, connectionListVerb())
			}
			if binding.Refresh.EverySeconds != connectionsEverySeconds {
				t.Fatalf("list refreshes every %d seconds, want %d", binding.Refresh.EverySeconds, connectionsEverySeconds)
			}
		}
	}
	if bindings == 0 {
		t.Fatal("no list binds a verb")
	}
}

func TestTheInterfaceRefusesAMalformedDeclaration(t *testing.T) {
	plugin := pluginDeclaration()
	plugin.UI = fstest.MapFS{contracts.UIDeclarationFile: &fstest.MapFile{Data: []byte("{")}}
	if _, err := loadInterface(plugin); !errors.Is(err, contracts.ErrUIDeclaration) {
		t.Fatalf("got %v, want %v", err, contracts.ErrUIDeclaration)
	}
}

func TestTheInterfaceRefusesABrokenDeclaration(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contracts.UIDeclaration)
		want   error
	}{
		{
			name:   "rail label is not a key of the catalog",
			mutate: func(d *contracts.UIDeclaration) { d.Rail[0].Label = "github.ui.rail.missing" },
			want:   contracts.ErrUIText,
		},
		{
			name:   "rail opens a view the plugin does not declare",
			mutate: func(d *contracts.UIDeclaration) { d.Rail[0].Opens = "github.nope" },
			want:   contracts.ErrUIOpens,
		},
		{
			name:   "rail icon is neither a checked icon nor an icon name",
			mutate: func(d *contracts.UIDeclaration) { d.Rail[0].Icon = "missing.svg" },
			want:   contracts.ErrUIIcon,
		},
		{
			name:   "list reads a verb the plugin does not declare",
			mutate: func(d *contracts.UIDeclaration) { d.Views[0].Root.Bind.Verb = []string{"github", "nope"} },
			want:   contracts.ErrUIVerb,
		},
		{
			name:   "list refreshes more often than every 5 seconds",
			mutate: func(d *contracts.UIDeclaration) { d.Views[0].Root.Bind.Refresh.EverySeconds = 4 },
			want:   contracts.ErrUIBinding,
		},
		{
			name:   "list refreshes less often than once a day",
			mutate: func(d *contracts.UIDeclaration) { d.Views[0].Root.Bind.Refresh.EverySeconds = 86401 },
			want:   contracts.ErrUIBinding,
		},
		{
			name:   "field path is not a JSON pointer",
			mutate: func(d *contracts.UIDeclaration) { cardFields(d)[0].Path = "name" },
			want:   contracts.ErrUIPointer,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := pluginDeclaration()
			plugin.UI = uiFilesWith(t, tc.mutate)
			if _, err := loadInterface(plugin); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
