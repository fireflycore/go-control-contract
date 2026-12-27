package routing

import (
	"bytes"
	"regexp"
	"slices"
	"testing"
)

func TestExternalApproval(t *testing.T) {
	cap := sample()
	raw, _ := cap.Marshal()
	cap, _ = ParseCapability(raw, Digest(raw), cap.Binding)
	scope := Scope{
		Env:       "prod",
		Cluster:   "a",
		Namespace: "demo",
	}
	pin := DescriptorRef{
		Ref:    "s3://artifacts/demo/v1.2.3.pb",
		SHA256: Digest([]byte("descriptor")),
	}
	rpc := Entry{
		Host:       "api.example",
		FullMethod: write,
	}
	http := Entry{
		Host:       "api.example",
		Verb:       "GET",
		Path:       "/orders/{id}",
		FullMethod: read,
	}
	approval := Approval{
		Binding:         cap.Binding,
		Digest:          Digest(raw),
		InternalMethods: []string{},
		External:        []Entry{http, rpc},
	}
	r := Release{
		Version:    2,
		Scope:      scope,
		Services:   []Approval{approval},
		Descriptor: &pin,
	}
	b, err := r.Marshal()
	if err != nil || approval.External[0] != http {
		t.Fatal(err)
	}
	v, err := ParseRelease(b, Digest(b), scope)
	if err != nil || v.Services[0].Check(cap) != nil || len(v.Services[0].InternalMethods) != 0 {
		t.Fatal(v, err)
	}
	slices.Reverse(approval.External)
	if got, _ := r.Marshal(); !bytes.Equal(b, got) {
		t.Fatal("unstable")
	}
	for _, field := range []string{
		"host",
		"path",
		"verb",
		"method",
		"rpc",
		"duplicate",
		"static",
		"alias",
		"pin",
		"scope",
		"missing",
		"extra",
		"endpoint",
		"rewrite",
	} {
		t.Run(field, func(t *testing.T) {
			bad := r
			bad.Services = slices.Clone(r.Services)
			a := &bad.Services[0]
			a.External = []Entry{http, rpc}
			switch field {
			case "host":
				a.External[0].Host = "*"
			case "path":
				a.External[0].Path = "/orders/{other}"
			case "verb":
				a.External[0].Verb = "POST"
			case "method":
				a.External[0].FullMethod = write
			case "rpc":
				a.External[1].FullMethod = "/foo/Other"
			case "duplicate":
				a.External = append(a.External, http)
			case "static":
				a.External = append(a.External, Entry{
					Host:       http.Host,
					Verb:       "GET",
					Path:       "/orders/all",
					FullMethod: read,
				})
			case "alias":
				bad.Descriptor = &DescriptorRef{
					Ref:    "s3://artifacts/demo/current.pb",
					SHA256: pin.SHA256,
				}
			case "pin":
				bad.Descriptor = &DescriptorRef{
					Ref:    pin.Ref,
					SHA256: "",
				}
			case "scope":
				bad.Scope.Namespace = "other"
			case "missing":
				bad.Descriptor = nil
			case "extra":
				a.External = nil
			case "endpoint":
				c := cap
				c.Methods = nil
				c.HTTPRoutes = nil
				c.EndpointOnly = true
				if a.Check(c) == nil {
					t.Fatal("endpoint granted")
				}
				return
			case "rewrite":
				data := bytes.Replace(b, []byte(`"host"`), []byte(`"strip_prefix":true,"host"`), 1)
				if _, err := ParseRelease(data, Digest(data), scope); err == nil {
					t.Fatal("accepted rewrite")
				}
				return
			}
			if _, err := bad.Marshal(); err == nil && a.Check(cap) == nil {
				t.Fatal("accepted", bad)
			}
		})
	}
}
func TestHTTPPatterns(t *testing.T) {
	p, err := PathPattern("/v1.0/{id}/detail/{name}")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(p)
	for _, path := range []string{"/v1.0/1/detail/a", "/v1.0/1./detail/.b", "/v1.0/a-b/detail/123"} {
		if !re.MatchString(path) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{
		"/v1x0/1/detail/a",
		"/v1.0/1/detail",
		"/v1.0//detail/a",
		"/v1.0/../detail/a",
		"/v1.0/1/detail/a%2fb",
		"/v1.0/1/detail/a/b",
	} {
		if re.MatchString(path) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/v/{id}/{id}", "/v/{id=*}", "/{x.y}", "/v/*", "/v/./", "/v/{a}:run"} {
		if _, err := PathPattern(path); err == nil {
			t.Fatal(path)
		}
	}
	if !Overlap("/v/{id}/a", "/v/b/{id}") || Overlap("/v/{id}/a", "/v/{name}/b") || Overlap("/v/{id}", "/v/a/b") {
		t.Fatal("intersection")
	}
}
