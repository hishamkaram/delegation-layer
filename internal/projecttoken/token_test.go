package projecttoken

import (
	"encoding/base64"
	"testing"

	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
)

func TestProjectTokenPreservesLegacyAndSeparatesPathVersion(t *testing.T) {
	legacy := taskdirectory.DirectoryIdentity{Path: "/project", Device: 7, Inode: 19}
	token, err := Encode(legacy)
	if err != nil {
		t.Fatal(err)
	}
	want := base64.RawURLEncoding.EncodeToString([]byte("{\"version\":1,\"project\":{\"path\":\"/project\",\"device\":7,\"inode\":19}}\n"))
	if token != want {
		t.Fatalf("legacy token bytes changed: %s", token)
	}
	path := taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: "/project"}
	token, err = Encode(path)
	if err != nil {
		t.Fatal(err)
	}
	want = base64.RawURLEncoding.EncodeToString([]byte("{\"version\":2,\"project\":{\"path\":\"/project\"}}\n"))
	if token != want {
		t.Fatalf("path token lacks explicit v2 path authority: %s", token)
	}
	decoded, err := Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	if decoded != path {
		t.Fatalf("decoded binding=%+v, want %+v", decoded, path)
	}
	for _, data := range []string{
		"{\"version\":1,\"project\":{\"path\":\"/project\",\"device\":0,\"inode\":0,\"kind\":\"path-v1\"}}\n",
		"{\"version\":2,\"project\":{\"path\":\"/project\",\"device\":7,\"inode\":19}}\n",
		"{\"version\":2,\"project\":{\"path\":\"/project\",\"device\":7,\"inode\":19,\"kind\":\"path-v1\"}}\n",
	} {
		if _, err = Parse(base64.RawURLEncoding.EncodeToString([]byte(data))); err == nil {
			t.Fatalf("accepted mixed token: %s", data)
		}
	}
}
