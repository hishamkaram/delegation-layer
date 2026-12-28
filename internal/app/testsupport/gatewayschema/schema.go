// Package gatewayschema checks output against the types of the Gateway that
// go.mod pins. That Gateway rejects a whole reply when it finds a field its
// types do not declare, even after a task was created.
package gatewayschema

import (
	"encoding/json"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

const gatewayModule = "github.com/hishamkaram/delegation-layer-gateway"

// Load returns one type the pinned Gateway declares. The Gateway keeps these
// types internal, so they are read from its source and cannot be imported.
func Load(t *testing.T, directory, name string) types.Type {
	t.Helper()
	loaded, err := packages.Load(&packages.Config{Context: t.Context(), Mode: packages.LoadTypes}, gatewayModule+"/"+directory)
	if err != nil || len(loaded) != 1 || len(loaded[0].Errors) != 0 {
		t.Fatalf("load the pinned Gateway package %s: %v, %v", directory, loaded, err)
	}
	declared := loaded[0].Types.Scope().Lookup(name)
	if declared == nil {
		t.Fatalf("the pinned Gateway no longer declares %s in %s", name, directory)
	}
	return declared.Type()
}

// Rejected lists the paths in one JSON value that the declared type does not
// declare. A value of another shape stops the test, because the Gateway rejects
// that too. Raw JSON, maps and types that decode themselves are not looked into.
func Rejected(t *testing.T, value []byte, declared types.Type) []string {
	t.Helper()
	return rejected(t, value, declared, "")
}

func rejected(t *testing.T, value []byte, declared types.Type, path string) []string {
	t.Helper()
	if decodesItself(declared) || string(value) == "null" {
		return nil
	}
	switch shape := declared.Underlying().(type) {
	case *types.Pointer:
		return rejected(t, value, shape.Elem(), path)
	case *types.Basic:
		decode(t, value, scalar(shape), path)
		return nil
	case *types.Slice:
		if types.Identical(shape.Elem().Underlying(), types.Typ[types.Byte]) {
			decode(t, value, new([]byte), path)
			return nil
		}
		var items []json.RawMessage
		decode(t, value, &items, path)
		var found []string
		for _, item := range items {
			found = append(found, rejected(t, item, shape.Elem(), path+"[]")...)
		}
		return found
	case *types.Struct:
		var members map[string]json.RawMessage
		decode(t, value, &members, path)
		accepted := fields(shape)
		var found []string
		for name, member := range members {
			field, ok := accepted[name]
			if !ok {
				found = append(found, path+"."+name)
				continue
			}
			found = append(found, rejected(t, member, field, path+"."+name)...)
		}
		return found
	default:
		return nil
	}
}

func decode(t *testing.T, value []byte, target any, path string) {
	t.Helper()
	if err := json.Unmarshal(value, target); err != nil {
		t.Fatalf("value at %q does not have the shape the pinned Gateway declares: %v", path, err)
	}
}

func scalar(shape *types.Basic) any {
	switch info := shape.Info(); {
	case info&types.IsString != 0:
		return new(string)
	case info&types.IsBoolean != 0:
		return new(bool)
	default:
		return new(float64)
	}
}

func decodesItself(declared types.Type) bool {
	method, _, _ := types.LookupFieldOrMethod(declared, true, nil, "UnmarshalJSON")
	_, ok := method.(*types.Func)
	return ok
}

func fields(structure *types.Struct) map[string]types.Type {
	accepted := map[string]types.Type{}
	for index := range structure.NumFields() {
		field := structure.Field(index)
		name, _, _ := strings.Cut(reflect.StructTag(structure.Tag(index)).Get("json"), ",")
		if embedded, ok := field.Type().Underlying().(*types.Struct); ok && field.Embedded() && name == "" {
			for inner, declared := range fields(embedded) {
				accepted[inner] = declared
			}
			continue
		}
		if name != "" && name != "-" {
			accepted[name] = field.Type()
		}
	}
	return accepted
}
