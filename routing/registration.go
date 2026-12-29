package routing

import (
	"net/netip"
	"strconv"
	"strings"
)

// Registration 保存发布激活与两个控制面共同核对的最小登记证据。
type Registration struct {
	// Consul 返回的服务实例标识。
	Id string `json:"ID"`
	// 实例在 Consul 登记的逻辑服务名。
	Service string
	// 实例的实际连接地址，服务地址留空时取节点地址。
	Address string
	// 实例实际监听的端口。
	Port int
	// 含集群标识的 Consul 标签。
	Tags []string
	// 承载实例身份、身份摘要及接管代次的登记元数据。
	Meta map[string]string
	// 节点及服务级健康检查，必须包含 TCP 和租约检查。
	Checks []Check
}

// Check 保存 Consul 健康检查结果，字段名与其 HTTP 接口一致。
type Check struct {
	// 用于区分端口探测和特定代次的接管租约。
	CheckId string `json:"CheckID"`
	// 检查所属的实例标识，节点级检查为空。
	ServiceId string `json:"ServiceID"`
	// Consul 返回的健康状态。
	Status string
}

// validAddress 接受可用于单播的具体地址，包括本机回环地址。
func validAddress(address string) bool {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

// EndpointAddress 在服务未提供地址时按 Consul 规则使用节点地址。
func EndpointAddress(service, node string) string {
	if addr := strings.TrimSpace(service); addr != "" {
		return addr
	}
	return strings.TrimSpace(node)
}

// LogicalPort 识别范围和应用相符且健康检查通过的登记。
// 选择本版实例前先检查是否存在冲突的逻辑端口。
func (s Registration) LogicalPort(scope Scope, b Binding) (int, bool) {
	m := s.Meta
	if !scope.Valid() || !b.Valid() || !ValidSegment(s.Id) || !validAddress(s.Address) || s.Port < 1 || s.Port > 65535 ||
		s.Service != b.Service || m["namespace"] != scope.Namespace || m["env"] != scope.Env || m["app_id"] != b.AppId ||
		m["server_port"] != strconv.Itoa(s.Port) || m["protocol"] != "grpc" && m["protocol"] != "http" {
		return 0, false
	}
	port, err := strconv.Atoi(m["service_port"])
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != m["service_port"] {
		return 0, false
	}
	cluster := false
	for _, tag := range s.Tags {
		if v, ok := strings.CutPrefix(strings.TrimSpace(tag), "cluster="); ok {
			if v != scope.Cluster {
				return 0, false
			}
			cluster = true
		}
	}
	serviceCheck := false
	for _, check := range s.Checks {
		if check.Status != "passing" || check.ServiceId != "" && check.ServiceId != s.Id {
			return 0, false
		}
		serviceCheck = serviceCheck || check.ServiceId == s.Id
	}
	return port, cluster && serviceCheck
}

// Matches 核对完整发布身份、端口、身份摘要以及同一实例的 TCP 与租约检查。
func (s Registration) Matches(scope Scope, b Binding, digest string) bool {
	port, ok := s.LogicalPort(scope, b)
	if !ok || port != b.Port || !ValidDigest(digest) {
		return false
	}
	m := s.Meta
	weight, _ := strconv.Atoi(m["weight"])
	managed, err := strconv.Atoi(m["managed_port"])
	gen, _ := strconv.ParseUint(m["slot_generation"], 10, 64)
	run := m["agent_run_id"]
	if err != nil || managed < 0 || managed > 65535 || strconv.Itoa(managed) != m["managed_port"] ||
		strconv.Itoa(weight) != m["weight"] || weight < 1 || weight > 65535 || gen == 0 || strconv.FormatUint(gen, 10) != m["slot_generation"] ||
		!ValidSegment(run) || m["app_instance_id"] != s.Id || m["dns"] != b.DNS || m["protocol"] != b.Protocol || m["binding_digest"] != digest {
		return false
	}
	for _, k := range []string{"agent_id", "app_name", "version", "kernel_language", "kernel_version"} {
		if strings.TrimSpace(m[k]) == "" {
			return false
		}
	}
	tcp := false
	lease := false
	for _, check := range s.Checks {
		if check.ServiceId != s.Id {
			continue
		}
		switch check.CheckId {
		case "service:" + s.Id + ":tcp":
			tcp = true
		case "service:" + s.Id + ":agent-lease:" + run + ":" + m["slot_generation"]:
			lease = true
		}
	}
	if !tcp || !lease {
		return false
	}
	_, err = Registered(s.Tags)
	return err == nil
}
