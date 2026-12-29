package github

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"testing"
	"testing/fstest"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/plugin"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const connectionsEverySeconds = 300

var errNotThePluginsRead = errors.New("list does not read the plugin connection verb on its period")

func connectionListVerb() []string {
	return []string{"github", "list"}
}

func connectorVerbs() []contracts.UIVerb {
	return []contracts.UIVerb{{Path: connectionListVerb(), Owner: kind, ReadOnly: true}}
}

func loadInterface(declared plugin.Plugin) (ui.Bundle, error) {
	bundle, err := plugin.LoadUI(&declared)
	if err != nil {
		return ui.Bundle{}, err
	}
	if err := bundle.CheckVerbs(connectorVerbs()); err != nil {
		return ui.Bundle{}, err
	}
	if err := checkPluginReads(bundle); err != nil {
		return ui.Bundle{}, err
	}
	return bundle, nil
}

func checkPluginReads(bundle ui.Bundle) error {
	for index := range bundle.Declaration.Views {
		for _, binding := range listBindings(&bundle.Declaration.Views[index].Root) {
			if binding.Refresh.EverySeconds != connectionsEverySeconds {
				return errNotThePluginsRead
			}
		}
	}
	return nil
}

func decodeDeclaration(files fs.FS) (ui.Declaration, error) {
	data, err := fs.ReadFile(files, ui.DeclarationFile)
	if err != nil {
		return ui.Declaration{}, err
	}
	var declaration ui.Declaration
	if err := json.Unmarshal(data, &declaration); err != nil {
		return ui.Declaration{}, err
	}
	return declaration, nil
}

func uiFilesWith(t *testing.T, mutate func(*ui.Declaration)) fstest.MapFS {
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
	files[ui.DeclarationFile] = &fstest.MapFile{Data: data}
	return files
}

func listBindings(block *ui.Block) []*ui.Binding {
	var found []*ui.Binding
	if block.Type == ui.BlockList && block.Bind != nil {
		found = append(found, block.Bind)
	}
	for index := range block.Children {
		found = append(found, listBindings(&block.Children[index])...)
	}
	return found
}

func declaredFields(block *ui.Block) []ui.Field {
	found := slices.Clone(block.Fields)
	for index := range block.Children {
		found = append(found, declaredFields(&block.Children[index])...)
	}
	return found
}

func connectionCard(declaration *ui.Declaration) *ui.Block {
	return &declaration.Views[0].Root.Children[0]
}

func cardFields(declaration *ui.Declaration) []ui.Field {
	return connectionCard(declaration).Children[0].Fields
}

func TestTheInterfaceLoadsAndItsVerbsAreDeclared(t *testing.T) {
	declared := pluginDeclaration()
	if err := plugin.ValidateUI(&declared); err != nil {
		t.Fatal(err)
	}
	if _, err := loadInterface(declared); err != nil {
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
		bindings += len(listBindings(&bundle.Declaration.Views[index].Root))
	}
	if bindings == 0 {
		t.Fatal("no list binds a verb")
	}
}

func TestEveryFieldLabelsItsOwnPointer(t *testing.T) {
	bundle, err := loadInterface(pluginDeclaration())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"github.ui.field.name": "/name"}
	got := make(map[string]string)
	for index := range bundle.Declaration.Views {
		for _, field := range declaredFields(&bundle.Declaration.Views[index].Root) {
			if previous, seen := got[field.Label]; seen {
				t.Fatalf("label %q labels both %q and %q", field.Label, previous, field.Path)
			}
			got[field.Label] = field.Path
		}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("fields are %v, want %v", got, want)
	}
}

func TestTheInterfaceRefusesAMalformedDeclaration(t *testing.T) {
	declared := pluginDeclaration()
	declared.UI = fstest.MapFS{ui.DeclarationFile: &fstest.MapFile{Data: []byte("{")}}
	if _, err := loadInterface(declared); !errors.Is(err, ui.ErrDeclaration) {
		t.Fatalf("got %v, want %v", err, ui.ErrDeclaration)
	}
}

func TestTheInterfaceRefusesABrokenDeclaration(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ui.Declaration)
		want   error
	}{
		{
			name:   "list reads a verb the plugin does not declare",
			mutate: func(d *ui.Declaration) { d.Views[0].Root.Bind.Verb = []string{"github", "nope"} },
			want:   ui.ErrVerb,
		},
		{
			name: "list refreshes on another period than the plugin period",
			mutate: func(d *ui.Declaration) {
				d.Views[0].Root.Bind.Refresh.EverySeconds = connectionsEverySeconds + 1
			},
			want: errNotThePluginsRead,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			declared := pluginDeclaration()
			declared.UI = uiFilesWith(t, tc.mutate)
			if _, err := loadInterface(declared); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
