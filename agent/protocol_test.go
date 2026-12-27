package agent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/fireflycore/go-control-contract/routing"
)

func fixture[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := Decode[T](raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestManagementFixtures(t *testing.T) {
	hello := fixture[WatchEvent](t, "connected")
	pulse := fixture[WatchEvent](t, "heartbeat")
	if !hello.Valid("connected") || !pulse.Valid("heartbeat") || pulse.Valid("connected") {
		t.Fatal("invalid events")
	}
	pulse.Handshake = hello.Handshake
	if pulse.Valid("heartbeat") {
		t.Fatal("heartbeat with session")
	}
	n := fixture[RegisterCommand](t, "register")
	q := fixture[OwnershipCommand](t, "ownership")
	d := fixture[DrainCommand](t, "drain")
	x := fixture[DeregisterCommand](t, "deregister")
	if n.Version != Version || hello.Session != n.Session || q.Header != n.Header || d.Header != q.Header || x.Header != q.Header || n.Validate() != nil || q.NodeKey != n.Key() || d.Key() != n.Key() || x.Key() != n.Key() || d.Validate() != nil || x.Validate() != nil {
		t.Fatal("fixture mismatch")
	}
	raw, err := os.ReadFile("../routing/testdata/orders.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := routing.ParseCapability(raw, n.CapabilityDigest, n.Binding()); err != nil {
		t.Fatal(err)
	}
	s := LocalService{
		Node:           n.ServiceNode,
		AgentId:        hello.AgentId,
		AgentRunId:     n.AgentRunId,
		SlotGeneration: 7,
		State:          StateServing,
		LeaseStatus:    LeaseConfirmed,
	}
	if !s.ValidFor("/register", "registered") || !s.ValidFor("/ownership", "ownership") || s.BuildDrainRequest("20s") != d.DrainRequest || s.BuildDeregisterRequest() != x.DeregisterRequest {
		t.Fatal("receipt mismatch")
	}
	s.State = StateDraining
	s.LeaseStatus = LeaseStopped
	s.OfflineAction = DrainAction
	if s.ValidFor("/drain", "draining") || s.ValidFor("/deregister", "offline_pending") || !s.ValidFor("/drain", "offline_pending") {
		t.Fatal("pending action mismatch")
	}
	s.RemoteConfirmed = true
	if !s.ValidFor("/drain", "draining") || s.ValidFor("/drain", "offline_pending") {
		t.Fatal("lost confirmation")
	}
	s.State = StateDeregistered
	s.OfflineAction = DeregisterAction
	s.Node = ServiceNode{
		App: Application{
			Id:         n.App.Id,
			InstanceId: n.App.InstanceId,
		},
	}
	if !s.ValidFor("/deregister", "deregistered") {
		t.Fatal("terminal snapshot")
	}
}

func TestStrictManagementJSON(t *testing.T) {
	n := fixture[RegisterCommand](t, "register")
	b, _ := json.Marshal(n)
	for _, bad := range []string{
		string(b) + "{}", strings.Replace(string(b), `"version":2`, `"version":2,"version":2`, 1),
		strings.Replace(string(b), `"version":2`, `"Version":2`, 1),
		strings.Replace(string(b), `"app":{`, `"app":{"secret":"leak",`, 1),
		strings.Replace(string(b), "{", `{"methods":[],`, 1),
		strings.Replace(string(b), "{", `{"example-only":true,`, 1),
	} {
		if _, err := Decode[RegisterCommand]([]byte(bad)); err == nil || strings.Contains(err.Error(), n.SessionId) {
			t.Fatal("accepted or exposed invalid input")
		}
	}
	if ValidFailure("/register", 404, "service_not_found") || ValidFailure("/register", 202, "offline_pending") || !ValidFailure("/ownership", 202, "registration_pending") || !ValidFailure("/drain", 409, "stale_generation") {
		t.Fatal("error code mismatch")
	}
}

// TestRegistrationBinding 用同一份订单样本核对发布身份、登记报文和实际声明的域名。
func TestRegistrationBinding(t *testing.T) {
	node := fixture[RegisterCommand](t, "register").ServiceNode
	published := node.Service.Binding(node.App.Id, node.Protocol)
	if published != node.Binding() || published.Port != 9090 || published.DNS != "orders.demo.svc.cluster.local" {
		t.Fatalf("发布与登记的服务身份不一致，发布 %+v，登记 %+v", published, node.Binding())
	}
	data, err := json.Marshal(node.Service)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"name":"orders","type":"svc","namespace":"demo","cluster_domain":"cluster.local","port":9090,"weight":100}`
	if string(data) != want {
		t.Fatalf("登记报文的 service 字段发生变化 %s", data)
	}

	node.Service.Weight++
	node.ServerPort++
	node.App.InstanceId = "orders-02"
	if node.Binding() != published {
		t.Fatal("实例参数改变了发布身份")
	}

	// 由服务目录还原的节点可能缺少域名片段，此时仍须使用登记时的完整域名。
	node.Service.Type = ""
	node.Service.ClusterDomain = ""
	if node.Binding() != published {
		t.Fatal("未保留登记域名")
	}
	node.DNS = "other.demo.svc.cluster.local"
	if node.Binding() == published || node.Binding().DNS != node.DNS {
		t.Fatal("重新构造域名掩盖了登记与发布的差异")
	}
}
