package descriptor

import (
	"slices"
	"strings"

	"github.com/fireflycore/go-control-contract/routing"
)

// Transcodable 仅从服务登记中选择可安全转码的入口。协议中未登记的注解不能创建路由。
// 同一转码器能看到启用的 protobuf 服务的全部注解，隐藏的重叠模板也要排除。
func (idx Index) Transcodable(services []routing.LiveService) map[string][]routing.HTTPRoute {
	names := map[string]bool{}
	name := func(path string) string {
		svc, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		return svc
	}
	for _, s := range services {
		for _, h := range s.HTTP {
			names[name(h.FullMethod)] = true
		}
	}
	byVerb := map[string][]routing.HTTPRoute{}
	for path, m := range idx {
		if names[name(path)] {
			for _, h := range m.Routes {
				byVerb[h.Verb] = append(byVerb[h.Verb], h)
			}
		}
	}
	result := map[string][]routing.HTTPRoute{}
	for _, s := range services {
		for _, h := range s.HTTP {
			m, ok := idx[h.FullMethod]
			if !ok || m.httpError != nil || !slices.Contains(m.Routes, h) {
				continue
			}
			rpc := routing.RPC{
				Path:      h.FullMethod,
				Signature: m.Signature,
			}
			if !slices.Contains(s.Methods, rpc) {
				continue
			}
			overlaps := 0
			for _, other := range byVerb[h.Verb] {
				if routing.Overlap(h.Path, other.Path) {
					overlaps++
				}
			}
			if overlaps == 1 {
				result[s.Binding.Service] = append(result[s.Binding.Service], h)
			}
		}
	}
	return result
}
