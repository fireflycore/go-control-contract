package routing

import "testing"

// TestRegistrationEligibility 先识别同范围的逻辑端口冲突，再按发布绑定选择实例。
func TestRegistrationEligibility(t *testing.T) {
	scope := Scope{
		Env:       "prod",
		Cluster:   "cluster-a",
		Namespace: "demo",
	}
	b := sample().Binding
	digest := Digest([]byte("orders"))
	r := Registration{
		Id:      "orders-01",
		Service: b.Service,
		Address: EndpointAddress("", " 127.0.0.1 "),
		Port:    19090,
		Tags:    []string{"cluster=cluster-a"},
		Meta: map[string]string{
			"app_id":            b.AppId,
			"app_instance_id":   "orders-01",
			"app_name":          "orders",
			"agent_id":          "agent-a",
			"agent_run_id":      "run-01",
			"slot_generation":   "7",
			"version":           "v1",
			"kernel_language":   "go",
			"kernel_version":    "v1",
			"env":               scope.Env,
			"namespace":         scope.Namespace,
			"protocol":          b.Protocol,
			"dns":               b.DNS,
			"service_port":      "9090",
			"server_port":       "19090",
			"managed_port":      "0",
			"weight":            "100",
			"capability_digest": digest,
		},
		Checks: []Check{
			{
				CheckId:   "service:orders-01:tcp",
				ServiceId: "orders-01",
				Status:    "passing",
			},
			{
				CheckId:   "service:orders-01:agent-lease:run-01:7",
				ServiceId: "orders-01",
				Status:    "passing",
			},
		},
	}
	if !r.Matches(scope, b, digest) || EndpointAddress(" 192.0.2.1 ", r.Address) != "192.0.2.1" {
		t.Fatal("正确登记未入选或服务地址未优先使用")
	}
	r.Meta["service_port"] = "9091"
	if port, ok := r.LogicalPort(scope, b); !ok || port != 9091 || r.Matches(scope, b, digest) {
		t.Fatal("同一应用的其他逻辑端口应参与冲突检查，不能成为当前端点")
	}
	r.Meta["service_port"] = "9090"
	for key, invalid := range map[string]string{
		"app_id":            "other",
		"app_instance_id":   "orders-02",
		"agent_id":          " ",
		"namespace":         "other",
		"env":               "dev",
		"dns":               "other.demo.svc.cluster.local",
		"protocol":          "http",
		"server_port":       "9090",
		"service_port":      "09090",
		"managed_port":      "65536",
		"weight":            "0",
		"capability_digest": Digest(nil),
		"agent_run_id":      "run-02",
		"slot_generation":   "8",
	} {
		valid := r.Meta[key]
		r.Meta[key] = invalid
		if r.Matches(scope, b, digest) {
			t.Errorf("字段 %s 不符时仍然入选", key)
		}
		r.Meta[key] = valid
	}
	other := r
	other.Tags = []string{"cluster=cluster-a", "cluster=cluster-b"}
	if _, ok := other.LogicalPort(scope, b); ok {
		t.Fatal("集群标签冲突的登记参与了端口检查")
	}
	for _, checks := range [][]Check{nil, r.Checks[:1], r.Checks[1:]} {
		other := r
		other.Checks = checks
		if other.Matches(scope, b, digest) {
			t.Fatal("缺少 TCP 或租约检查时仍然入选")
		}
	}
	r.Checks[0].Status = "critical"
	if r.Matches(scope, b, digest) {
		t.Fatal("健康检查失败时仍然入选")
	}
}

func TestEndpointAddresses(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "::1", "192.0.2.1", "2001:db8::1"} {
		if !validAddress(address) {
			t.Error(address)
		}
	}
	for _, address := range []string{"", "::", "0.0.0.0", "::ffff:0.0.0.0", "ff02::1", "224.0.0.1", "255.255.255.255", "::ffff:255.255.255.255", "fe80::1%en0", "host.test"} {
		if validAddress(address) {
			t.Error(address)
		}
	}
}
