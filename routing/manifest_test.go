package routing

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestManifestRoundTrip(t *testing.T) {
	rpc := RPC{Path: "/shop.Items/Get", Signature: Digest(nil)}
	primary := HTTPRoute{Verb: "GET", Path: "/v1/items/{id}", FullMethod: rpc.Path}
	alias := HTTPRoute{Verb: "POST", Path: "/items", FullMethod: rpc.Path}
	got, hs, err := RegisteredManifest([]string{alias.Tag(), rpc.Tag(), "cluster=test", primary.Tag()})
	if err != nil || !slices.Equal(got, []RPC{rpc}) || !slices.Equal(hs, []HTTPRoute{primary, alias}) {
		t.Fatal(got, hs, err)
	}
	for _, tags := range [][]string{{primary.Tag()}, {rpc.Tag(), primary.Tag(), primary.Tag()}, {rpc.Tag(), "http=GET /items /wrong.Service/Get"}, {rpc.Tag(), primary.Tag(), "http=GET /v1/items/item " + rpc.Path}, {rpc.Tag(), "http=GET invalid " + rpc.Path}} {
		if _, _, err := RegisteredManifest(tags); err == nil {
			t.Fatal(tags)
		}
	}
}

func TestDescriptorCurrent(t *testing.T) {
	d := DescriptorCurrent{Namespace: "demo", Schema: DescriptorSchema, Version: "v0.2.9", DescriptorRef: DescriptorRef{Ref: "s3://bucket/demo/v0.2.9.pb", SHA256: Digest(nil)}}
	raw, _ := json.Marshal(d)
	if got, err := ParseDescriptorCurrent(raw, "demo"); err != nil || got != d {
		t.Fatal(got, err)
	}
	if _, err := ParseDescriptorCurrent(raw, "peer"); err == nil {
		t.Fatal("cross product")
	}
	next := d
	next.Version = "v0.2.10"
	if !d.Precedes(next) || next.Precedes(d) || d.Precedes(d) {
		t.Fatal("non monotonic")
	}
	raw, _ = json.Marshal(next)
	if _, err := ParseDescriptorCurrent(raw, "demo"); err == nil {
		t.Fatal("mismatched version")
	}
}

func TestDuplicateOwnersDoNotWinByOrder(t *testing.T) {
	a := RPC{Path: "/a.Service/Get", Signature: Digest(nil)}
	b := RPC{Path: "/a.Service/List", Signature: Digest([]byte("other"))}
	services := []LiveService{{Methods: []RPC{a, b}, HTTP: []HTTPRoute{{FullMethod: a.Path}}}, {Methods: []RPC{a}}}
	if paths := UniqueOwners(services); !slices.Equal(paths, []string{a.Path}) || !slices.Equal(services[0].Methods, []RPC{b}) || len(services[0].HTTP) != 0 || len(services[1].Methods) != 0 {
		t.Fatal(paths, services)
	}
}
