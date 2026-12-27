package routing

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	read  = "/shop.v1.Order/Read"
	write = "/shop.v1.Order/Create"
)

func sample() Capability {
	return Capability{
		Version: 2,
		Binding: Binding{
			AppId:    "orders-app",
			Service:  "orders",
			Protocol: "grpc",
			DNS:      "orders.demo.svc.cluster.local",
			Port:     9090,
		},
		Methods: []Method{
			{
				FullMethod: read,
				Idempotent: true,
			},
			{FullMethod: write},
		},
		HTTPRoutes: []HTTPRoute{
			{
				Verb:       "GET",
				Path:       "/orders/{id}",
				FullMethod: read,
			},
		},
	}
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
	cap := sample()
	business, err := cap.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	check("orders", business)
	slices.Reverse(cap.Methods)
	again, err := cap.Marshal()
	if err != nil || !bytes.Equal(again, business) || cap.Methods[0].FullMethod != write {
		t.Fatal("unstable encoding")
	}
	auth := Capability{
		Version: 2,
		Binding: Binding{
			AppId:    "authz-app",
			Service:  "authz",
			Protocol: "grpc",
			DNS:      "authz.demo.svc.cluster.local",
			Port:     9091,
		},
		EndpointOnly: true,
		Methods:      []Method{},
		HTTPRoutes:   []HTTPRoute{},
	}
	endpoint, err := auth.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	check("authz", endpoint)
	release := Release{
		Version: 2,
		Scope: Scope{
			Env:       "prod",
			Cluster:   "cluster-a",
			Namespace: "demo",
		},
		Services: []Approval{
			{
				Binding:         cap.Binding,
				Digest:          Digest(business),
				InternalMethods: []string{write, read},
			},
			{
				Binding:         auth.Binding,
				Digest:          Digest(endpoint),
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
		c, err := ParseCapability(raw, approval.Digest, approval.Binding)
		if err != nil || approval.Check(c) != nil {
			t.Fatalf("bad capability: %v", err)
		}
	}
	if _, err := ParseRelease(data, a.ReleaseDigest, Scope{}); err == nil {
		t.Fatal("accepted foreign scope")
	}
	release.Services[1].Binding.DNS = cap.Binding.DNS
	if _, err := release.Marshal(); err == nil {
		t.Fatal("duplicate authority")
	}
}

func TestRejectMalformedArtifacts(t *testing.T) {
	c := sample()
	raw, _ := c.Marshal()
	for _, data := range []string{
		strings.Replace(string(raw), `"version":2`, `"version":2,"version":2`, 1),
		strings.Replace(string(raw), `"dns":`, `"unknown":0,"dns":`, 1),
		strings.Replace(string(raw), `"endpoint_only":false,`, "", 1),
		strings.Replace(string(raw), `"methods"`, `"METHODS"`, 1),
		string(raw) + "{}", string(raw) + "\n",
	} {
		if _, err := ParseCapability([]byte(data), Digest([]byte(data)), c.Binding); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	if _, err := ParseCapability(raw, Digest(nil), c.Binding); err == nil {
		t.Error("accepted bad digest")
	}
	for _, change := range []func(*Capability){
		func(c *Capability) { c.Methods = nil },
		func(c *Capability) {
			c.Methods = []Method{}
			c.HTTPRoutes = []HTTPRoute{}
		},
		func(c *Capability) { c.EndpointOnly = true },
		func(c *Capability) { c.Methods[0].FullMethod = "/pkg.Service/" },
		func(c *Capability) { c.Methods[0].FullMethod = write },
		func(c *Capability) { c.HTTPRoutes[0].FullMethod = "/pkg.Service/Other" },
		func(c *Capability) { c.HTTPRoutes = append(c.HTTPRoutes, c.HTTPRoutes[0]) },
		func(c *Capability) { c.HTTPRoutes[0].Path = "/bad/../path" },
		func(c *Capability) {
			c.HTTPRoutes = append(c.HTTPRoutes, HTTPRoute{
				Verb:       "GET",
				Path:       "/orders/{other}",
				FullMethod: write,
			})
		},
		func(c *Capability) { c.Binding.Protocol = "http" },
	} {
		v := sample()
		change(&v)
		if _, err := v.Marshal(); err == nil {
			t.Errorf("accepted invalid capability: %+v", v)
		}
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

// 构建能力可以换部署，发布对象的规范字节必须保持稳定。
func TestBindBuildCapability(t *testing.T) {
	for _, name := range []string{"orders", "authz"} {
		data, err := os.ReadFile("testdata/" + name + ".build.json")
		if err != nil {
			t.Fatal(err)
		}
		build, err := ParseBuildCapability(data)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := build.Marshal()
		if err != nil || !bytes.Equal(encoded, data) {
			t.Fatalf("%s 构建能力重编码后字节不一致 %v", name, err)
		}
		published, err := os.ReadFile("testdata/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var want Capability
		if err = json.Unmarshal(published, &want); err != nil {
			t.Fatal(err)
		}
		c, err := build.Bind(want.Binding)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := c.Marshal()
		if err != nil || !bytes.Equal(raw, published) {
			t.Fatal(name, err, string(raw))
		}
		other := want.Binding
		other.Protocol = "http"
		if _, err = build.Bind(other); err == nil {
			t.Fatal("accepted protocol mismatch")
		}
		if _, err = ParseCapability(data, Digest(data), want.Binding); err == nil {
			t.Fatal("accepted unbound release")
		}
		for _, bad := range [][]byte{
			published,
			append(bytes.Clone(data), '\n'),
			bytes.Replace(data, []byte(`"grpc"`), []byte(`"ftp"`), 1),
			bytes.Replace(data, []byte(`"version":2`), []byte(`"version":2,"version":2`), 1),
		} {
			if _, err = ParseBuildCapability(bad); err == nil {
				t.Fatal("accepted invalid build", string(bad))
			}
		}
	}
}
