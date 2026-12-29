package routing

import "strings"

// ServiceIdentity 保存发布和登记共用的逻辑服务身份。
// 实例的监听端口、分流权重和进程标识不参与部署身份计算。
type ServiceIdentity struct {
	// 发布范围内唯一的逻辑服务名。
	Name string `json:"name"`
	// 内部域名中的服务类型段。
	Type string `json:"type"`
	// 服务所属的发布命名空间。
	Namespace string `json:"namespace"`
	// 生成内部域名所用的集群域后缀。
	ClusterDomain string `json:"cluster_domain"`
	// 服务的逻辑端口，真实监听端口由节点另行记录。
	Port uint `json:"port"`
}

// DNS 返回服务的完整域名，端口由调用方按需拼接。
func (s ServiceIdentity) DNS() string {
	return strings.Join([]string{s.Name, s.Namespace, s.Type, s.ClusterDomain}, ".")
}

// Binding 从服务配置生成发布身份，逻辑端口与实例监听端口相互独立。
func (s ServiceIdentity) Binding(appId, protocol string) Binding {
	return s.BindingWithDNS(appId, protocol, s.DNS())
}

// BindingWithDNS 使用实例实际声明的域名，避免重新拼接后掩盖登记与发布的差异。
func (s ServiceIdentity) BindingWithDNS(appId, protocol, dns string) Binding {
	return Binding{
		AppId:    appId,
		Service:  s.Name,
		Protocol: protocol,
		DNS:      dns,
		Port:     int(s.Port),
	}
}
