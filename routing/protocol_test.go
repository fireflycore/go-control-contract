package routing

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const (
	read  = "/shop.v1.Order/Read"
	write = "/shop.v1.Order/Create"
)

func sample() Binding {
	return Binding{AppId: "orders-app", Service: "orders", Protocol: "grpc", DNS: "orders.demo.svc.cluster.local", Port: 9090}
}

func TestGoldenArtifacts(t *testing.T) {
	check := func(name string, raw []byte) {
		t.Helper()
		path := "testdata/" + name + ".json"
		if os.Getenv("UPDATE_ROUTING_FIXTURES") == "1" {
			if err := os.WriteFile(path, raw, 0644); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, raw) {
			t.Fatalf("%s changed: %v", path, err)
		}
	}
	orders := sample()
	auth := Binding{AppId: "authz-app", Service: "authz", Protocol: "grpc", DNS: "authz.demo.svc.cluster.local", Port: 9091}
	business, endpoint := orders.Bytes(), auth.Bytes()
	check("orders", business)
	check("authz", endpoint)
	release := Release{
		Descriptor: &DescriptorRef{Ref: "s3://descriptor/demo/v1.0.0.pb", SHA256: Digest([]byte("demo"))},
		Version:    2,
		Scope: Scope{
			Env:       "prod",
			Cluster:   "cluster-a",
			Namespace: "demo",
		},
		Services: []Approval{
			{
				Binding:         orders,
				Digest:          orders.Digest(),
				Signatures:      map[string]string{read: Digest([]byte(read)), write: Digest([]byte(write))},
				InternalMethods: []string{write, read},
			},
			{
				Binding:         auth,
				Digest:          auth.Digest(),
				InternalMethods: []string{},
			},
		},
	}
	data, err := release.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	check("release", data)
	ptr, _ := json.Marshal(Active{
		Generation:    42,
		ReleaseDigest: Digest(data),
	})
	check("active", ptr)
	a, err := ParseActive(ptr)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRelease(data, a.ReleaseDigest, release.Scope)
	if err != nil {
		t.Fatal(err)
	}
	for i, raw := range [][]byte{endpoint, business} {
		approval := r.Services[i]
		if err := approval.CheckBinding(raw); err != nil {
			t.Fatalf("bad binding: %v", err)
		}
	}
	if _, err := ParseRelease(data, a.ReleaseDigest, Scope{}); err == nil {
		t.Fatal("accepted foreign scope")
	}
	release.Services[1].Binding.DNS = orders.DNS
	if _, err := release.Marshal(); err == nil {
		t.Fatal("duplicate authority")
	}
}

func TestRejectMalformedArtifacts(t *testing.T) {
	b := sample()
	raw := b.Bytes()
	approval := Approval{Binding: b, Digest: b.Digest()}
	for _, data := range []string{
		strings.Replace(string(raw), `"app_id":`, `"app_id":"orders-app","app_id":`, 1),
		strings.Replace(string(raw), `"dns":`, `"unknown":0,"dns":`, 1),
		strings.Replace(string(raw), `"protocol"`, `"PROTOCOL"`, 1),
		string(raw) + "{}", string(raw) + "\n",
	} {
		if approval.CheckBinding([]byte(data)) == nil {
			t.Errorf("accepted %s", data)
		}
	}
	approval.Digest = Digest(nil)
	if approval.CheckBinding(raw) == nil {
		t.Fatal("accepted bad digest")
	}
	for _, data := range []string{
		`{}`,
		`{"generation":0,"release_digest":"` + Digest(raw) + `"}`,
		`{"generation":1,"release_digest":"../x"}`,
	} {
		if _, err := ParseActive([]byte(data)); err == nil {
			t.Error("invalid active accepted")
		}
	}
}
