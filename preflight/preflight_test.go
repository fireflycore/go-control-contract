package preflight

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/fireflycore/go-control-contract/routing"
)

func TestPreflightDeployment(t *testing.T) {
	target := routing.Scope{
		Env:       "dev",
		Cluster:   "a",
		Namespace: "demo",
	}
	side := Deployment{
		Env:        "dev",
		Cluster:    "a",
		Datacenter: "dc1",
		Namespaces: []string{"base", "demo"},
		Provider: Provider{
			Namespace: "base",
			Service:   "authz",
		},
	}
	gate := side
	gate.Namespaces = []string{"base", "web"}
	plan := Plan{
		Sidecar: side,
		Gateway: gate,
	}
	if err := plan.Validate(target); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Deployment){
		func(d *Deployment) { d.Datacenter = "dc2" },
		func(d *Deployment) { d.Env = "other" },
		func(d *Deployment) { d.Cluster = "other" },
		func(d *Deployment) { d.Provider.Service = "wrong" },
		func(d *Deployment) { d.Provider.Namespace = "web" },
		func(d *Deployment) { d.Namespaces = []string{"demo"} },
		func(d *Deployment) { d.Namespaces = []string{"base", "base"} },
	} {
		bad := plan
		change(&bad.Gateway)
		if bad.Gateway.Equal(gate) || bad.Validate(target) == nil {
			t.Fatal("accepted deployment", bad)
		}
	}
	target.Namespace = "missing"
	if plan.Validate(target) == nil {
		t.Fatal("unsubscribed target")
	}
}

// withdrawalInput 构造一份可在没有健康端点时校验的撤权快照。
func withdrawalInput(t *testing.T) Input {
	t.Helper()
	s := routing.Scope{
		Env:       "dev",
		Cluster:   "a",
		Namespace: "demo",
	}
	d := Deployment{
		Env:        "dev",
		Cluster:    "a",
		Datacenter: "dc1",
		Namespaces: []string{"auth", "demo"},
		Provider: Provider{
			Namespace: "auth",
			Service:   "authz",
		},
	}
	plan := Plan{
		Sidecar: d,
		Gateway: d,
	}
	binding := routing.Binding{
		Service:  "orders",
		AppId:    "app",
		DNS:      "orders.svc",
		Port:     9000,
		Protocol: "grpc",
	}
	raw := binding.Bytes()
	digest := routing.Digest(raw)
	r := routing.Release{
		Descriptor: &routing.DescriptorRef{Ref: "s3://descriptor/demo/v1.0.0.pb", SHA256: routing.Digest(nil)},
		Version:    2,
		Scope:      s,
		Services: []routing.Approval{
			{
				Binding:         binding,
				Digest:          digest,
				InternalMethods: []string{"/orders.Item/Get"},
				Signatures:      map[string]string{"/orders.Item/Get": routing.Digest(nil)},
			},
		},
	}
	data, err := r.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return Input{
		Target:     s,
		Plan:       plan,
		Withdrawal: true,
		Namespaces: []Namespace{
			{
				Release: r,
				Active: routing.Active{
					Generation:    3,
					ReleaseDigest: routing.Digest(data),
				},
				Bindings: map[string][]byte{
					digest: raw,
				},
			},
		},
	}
}

func TestPreflightChecksBindingsAndSubscriptions(t *testing.T) {
	in := withdrawalInput(t)
	plan := in.Plan
	ns := &in.Namespaces[0]
	digest := ns.Release.Services[0].Digest
	raw := ns.Bindings[digest]
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	in.Withdrawal = false
	if in.Validate() == nil {
		t.Fatal("missing provider")
	}
	in.Withdrawal = true
	in.Plan.Sidecar.Namespaces = []string{"auth"}
	if in.Validate() == nil {
		t.Fatal("missing internal subscriber")
	}
	in.Plan = plan
	ns.Bindings[digest] = []byte("{}")
	if in.Validate() == nil {
		t.Fatal("damaged binding")
	}
	ns.Bindings[digest] = raw
	ns.Release.Services[0].InternalMethods = []string{}
	if in.Validate() == nil {
		t.Fatal("damaged release")
	}
}

// TestCompilerHandle 分别验证两个角色的查询、编译以及失败时的回执行为。
func TestCompilerHandle(t *testing.T) {
	in := withdrawalInput(t)
	in.Plan.Gateway.Namespaces = []string{"auth"}
	ns := &in.Namespaces[0]
	ns.Release.Descriptor = nil
	ns.Release.Services[0].Signatures = nil
	ns.Release.Services[0].InternalMethods = []string{}
	canonical, err := ns.Release.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ns.Active.ReleaseDigest = routing.Digest(canonical)
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, plane := range []string{Sidecar, Gateway} {
		t.Run(plane, func(t *testing.T) {
			deployment := in.Plan.Sidecar
			if plane == Gateway {
				deployment = in.Plan.Gateway
			}
			calls := 0
			compiler := Compiler{
				Plane:      plane,
				Deployment: deployment,
				Compile: func(got Input) error {
					calls++
					if got.Target != in.Target || !got.Withdrawal {
						t.Fatal("编译器收到的快照与请求不符")
					}
					return nil
				},
			}
			var output bytes.Buffer
			checkReply := func(digest string) {
				t.Helper()
				var reply Reply
				if err := json.Unmarshal(output.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				if reply.Plane != plane || !reply.Deployment.Equal(deployment) || reply.Digest != digest {
					t.Fatalf("回执未绑定本次请求 %+v", reply)
				}
				output.Reset()
			}
			if err := compiler.Handle(ActionDescribe, nil, &output); err != nil {
				t.Fatal(err)
			}
			checkReply("")
			if calls != 0 {
				t.Fatal("查询部署信息时执行了编译")
			}
			if err := compiler.Handle(ActionCompile, bytes.NewReader(raw), &output); err != nil {
				t.Fatal(err)
			}
			checkReply(routing.Digest(raw))
			if calls != 1 {
				t.Fatalf("编译次数异常 %d", calls)
			}

			reject := func(action string, data []byte) {
				t.Helper()
				err := compiler.Handle(action, bytes.NewReader(data), &output)
				if err == nil || output.Len() != 0 || calls != 1 {
					t.Fatalf("非法请求进入编译或产生回执，操作 %q，错误 %v", action, err)
				}
			}
			reject("invalid", raw)
			reject(ActionCompile, append(bytes.Clone(raw), '\n'))
			reject(ActionCompile, bytes.Replace(raw, []byte(`"Withdrawal":true`), []byte(`"Withdrawal":false`), 1))
			compiler.Deployment.Cluster = "other"
			reject(ActionCompile, raw)
			compiler.Deployment = deployment
			failed := errors.New("离线编译失败")
			compiler.Compile = func(Input) error { return failed }
			if err := compiler.Handle(ActionCompile, bytes.NewReader(raw), &output); !errors.Is(err, failed) || output.Len() != 0 {
				t.Fatalf("编译错误未传递或错误生成回执 %v", err)
			}
		})
	}
}

// TestProviderAvailability 区分新增授权需要的健康证据和仅撤权时的检查。
func TestProviderAvailability(t *testing.T) {
	in := withdrawalInput(t)
	ns := &in.Namespaces[0]
	service := ns.Release.Services[0].Binding.Service
	provider := Provider{
		Namespace: in.Target.Namespace,
		Service:   service,
	}
	in.Plan.Sidecar.Provider = provider
	in.Plan.Gateway.Provider = provider
	if in.Validate() == nil {
		t.Fatal("authorization provider accepted business methods")
	}
	ns.Release.Services[0].InternalMethods = []string{}
	ns.Release.Services[0].Signatures = nil
	raw, err := ns.Release.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ns.Active.ReleaseDigest = routing.Digest(raw)
	if err := in.Validate(); err != nil {
		t.Fatalf("纯撤权不应依赖健康端点 %v", err)
	}
	in.Withdrawal = false
	if err := in.Validate(); err == nil || err.Error() != "no passing authorization endpoint" {
		t.Fatalf("新增授权时未发现授权端点缺失 %v", err)
	}

	// 仅声明端点数量不足以证明登记有效，撤权也不能携带错误的登记证据。
	ns.Endpoints = map[string][]routing.Registration{
		service: {{Service: service}},
	}
	for _, withdrawal := range []bool{false, true} {
		in.Withdrawal = withdrawal
		if err := in.Validate(); err == nil {
			t.Errorf("接受了无效的授权服务登记，撤权 %t", withdrawal)
		}
	}
}
