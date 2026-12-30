package routing

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// CatalogTag 缩小目录查询范围。实例仍须逐项核对身份、检查和租约。
func (s Scope) CatalogTag() string { return "scope=" + s.Env + "/" + s.Cluster + "/" + s.Namespace }

// LiveService 聚合同一身份的健康实例。HTTP 仅包含具有同一签名的所有实例共同声明的映射。
type LiveService struct {
	// 所有有效实例共同使用的应用标识及服务地址。
	Binding Binding
	// 至少有一个健康实例承载且签名一致的 RPC。
	Methods []RPC
	// 承载对应方法的实例共同声明的 HTTP 映射。
	HTTP []HTTPRoute
	// 通过身份与租约校验的实例，按实例标识排序。
	Instances []Registration
}

// Target 适配已有 xDS 编译器的上游模型，不产生发布记录或访问授权。
func (s LiveService) Target() Approval {
	a := Approval{
		Binding:    s.Binding,
		Digest:     s.Binding.Digest(),
		Signatures: map[string]string{},
	}
	for _, m := range s.Methods {
		a.InternalMethods = append(a.InternalMethods, m.Path)
		a.Signatures[m.Path] = m.Signature
	}
	return a
}

// DiscoverService 仅信任本范围由代理登记且通过两项健康检查的实例。
// 同名服务的身份冲突时隔离整组。混合签名时只撤下有冲突的方法。
func DiscoverService(scope Scope, name string, records []Registration) (LiveService, error) {
	var s LiveService
	sigs := map[string]string{}
	claims := map[HTTPRoute]int{}
	counts := map[string]int{}
	for _, r := range records {
		if r.Service != name || r.Meta["protocol"] != "grpc" || !slices.Contains(r.Tags, scope.CatalogTag()) {
			continue
		}
		port, err := strconv.Atoi(r.Meta["service_port"])
		if err != nil {
			continue
		}
		b := Binding{
			AppId:    r.Meta["app_id"],
			Service:  name,
			DNS:      r.Meta["dns"],
			Protocol: "grpc",
			Port:     port,
		}
		if !strings.HasPrefix(b.DNS, name+"."+scope.Namespace+".") || !r.Matches(scope, b, b.Digest()) {
			continue
		}
		methods, routes, err := RegisteredManifest(r.Tags)
		if err != nil {
			continue
		}
		if len(s.Instances) > 0 && s.Binding != b {
			return LiveService{}, fmt.Errorf("conflicting identities for %s", name)
		}
		s.Binding = b
		s.Instances = append(s.Instances, r)
		for _, m := range methods {
			// 空签名表示已发现冲突，后续实例不能恢复该方法。
			if prior, ok := sigs[m.Path]; ok && prior != m.Signature {
				sigs[m.Path] = ""
			} else {
				sigs[m.Path] = m.Signature
			}
			counts[m.Path]++
		}
		for _, h := range routes {
			claims[h]++
		}
	}
	for _, path := range slices.Sorted(maps.Keys(sigs)) {
		if sigs[path] != "" {
			s.Methods = append(s.Methods, RPC{
				Path:      path,
				Signature: sigs[path],
			})
		}
	}
	for h, n := range claims {
		// 滚动升级期间，未提供对应 RPC 的实例不参与该方法的映射计数。
		if sigs[h.FullMethod] != "" && counts[h.FullMethod] == n {
			s.HTTP = append(s.HTTP, h)
		}
	}
	SortHTTP(s.HTTP)
	slices.SortFunc(s.Instances, func(a, b Registration) int { return strings.Compare(a.Id, b.Id) })
	return s, nil
}

// UniqueOwners 对同一命名空间内被多个服务声明的 RPC 同时撤销两方投递，禁止按登记顺序抢占。
func UniqueOwners(services []LiveService) []string {
	counts := map[string]int{}
	var conflicts []string
	for _, s := range services {
		for _, m := range s.Methods {
			counts[m.Path]++
			if counts[m.Path] == 2 {
				conflicts = append(conflicts, m.Path)
			}
		}
	}
	for i := range services {
		s := &services[i]
		s.Methods = slices.DeleteFunc(s.Methods, func(m RPC) bool { return counts[m.Path] != 1 })
		s.HTTP = slices.DeleteFunc(s.HTTP, func(h HTTPRoute) bool { return counts[h.FullMethod] != 1 })
	}
	return conflicts
}
