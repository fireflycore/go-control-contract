package agent

import (
	"strings"
	"testing"
)

// TestNodeValidation 以 SDK 和代理共用的登记样本核对实例参数。
func TestNodeValidation(t *testing.T) {
	node := fixture[RegisterCommand](t, "register").ServiceNode
	for _, port := range []uint{0, 65535} {
		node.ManagedPort = port
		if err := node.Validate(); err != nil {
			t.Fatalf("有效管理端口 %d 被拒绝 %v", port, err)
		}
	}
	for _, tc := range []struct {
		field  string
		change func(*ServiceNode)
	}{
		{
			field:  "managed_port",
			change: func(n *ServiceNode) { n.ManagedPort = 65536 },
		},
		{
			field:  "app.env",
			change: func(n *ServiceNode) { n.App.Env = "test env" },
		},
		{
			field:  "service.weight",
			change: func(n *ServiceNode) { n.Service.Weight = 65536 },
		},
		{
			field:  "server_port",
			change: func(n *ServiceNode) { n.ServerPort = 0 },
		},
		{
			field:  "service.port",
			change: func(n *ServiceNode) { n.Service.Port = 65536 },
		},
	} {
		t.Run(tc.field, func(t *testing.T) {
			bad := node
			tc.change(&bad)
			if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("登记校验未指出字段 %s，实际错误 %v", tc.field, err)
			}
		})
	}

	// 缺少多项配置时，先报告同一项，方便两端定位。
	for range 20 {
		if err := (ServiceNode{}).Validate(); err == nil || !strings.Contains(err.Error(), "app.id") {
			t.Fatalf("首个缺失字段不稳定 %v", err)
		}
	}
}

// TestHealthCheckAddress 覆盖默认探测、显式主机和带方括号的 IPv6 地址。
func TestHealthCheckAddress(t *testing.T) {
	for _, address := range []string{"", "localhost:80", " app.local:9090 ", "127.0.0.1:1", "[::1]:65535"} {
		if err := (HealthCheckConfig{Address: address}).Validate(); err != nil {
			t.Errorf("探测地址 %q 被拒绝 %v", address, err)
		}
	}
	for _, address := range []string{"localhost", ":80", "host:", "host:0", "host:65536", "host:abc", "::1:80", "a b:80", "http://host:80"} {
		if err := (HealthCheckConfig{Address: address}).Validate(); err == nil {
			t.Errorf("接受了无效的探测地址 %q", address)
		}
	}
}

// TestCloneServiceNode 登记重放按值比较探测开关，同时保留未指定和显式关闭的区别。
func TestCloneServiceNode(t *testing.T) {
	node := fixture[RegisterCommand](t, "register").ServiceNode
	other := node.Clone()
	if !node.Equal(other) || node.HealthCheck.Enabled == other.HealthCheck.Enabled {
		t.Fatal("副本应与原登记内容相同，独立持有探测开关")
	}
	*other.HealthCheck.Enabled = false
	if node.Equal(other) || !*node.HealthCheck.Enabled {
		t.Fatal("修改副本影响了原始登记")
	}
	node.HealthCheck.Enabled = nil
	if node.Equal(other) || !node.Equal(node.Clone()) {
		t.Fatal("未指定探测开关时的比较结果不正确")
	}
}
