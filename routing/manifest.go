package routing

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Tag 保留方法与 HTTP 映射的归属。三个字段均由契约限制，不能包含空格。
func (h HTTPRoute) Tag() string { return "http=" + h.Verb + " " + h.Path + " " + h.FullMethod }

// SortHTTP 保证重放时不受服务注册顺序和 Consul 标签顺序影响。
func SortHTTP(routes []HTTPRoute) {
	slices.SortFunc(routes, func(a, b HTTPRoute) int {
		return cmp.Or(strings.Compare(a.FullMethod, b.FullMethod), strings.Compare(a.Verb, b.Verb), strings.Compare(a.Path, b.Path))
	})
}

// ValidateManifest 校验 HTTP 入口只能引用同一实例已登记的 RPC。
func ValidateManifest(methods []RPC, routes []HTTPRoute) error {
	if err := ValidateRPCs(methods); err != nil {
		return err
	}
	return validateMappings(methods, routes)
}

// validateMappings 只接受指向本实例 RPC 且动词和路径匹配范围互不重叠的入口。
func validateMappings(methods []RPC, routes []HTTPRoute) error {
	if len(routes) == 0 {
		return nil
	}
	paths := make(map[string]bool, len(methods))
	for _, m := range methods {
		paths[m.Path] = true
	}
	// 无变量的入口直接按动词和路径判重，只有模板需要做相交检查。
	exact := map[[2]string]bool{}
	templates := map[string][]string{}
	seen := map[string][]string{}
	for _, h := range routes {
		if !paths[h.FullMethod] || !validHTTP(h.Verb, h.Path) {
			return fmt.Errorf("invalid registered HTTP route %s", h.Tag())
		}
		key := [2]string{h.Verb, h.Path}
		if exact[key] {
			return fmt.Errorf("duplicate registered HTTP route %s", h.Tag())
		}
		exact[key] = true
		candidates := templates[h.Verb]
		if strings.Contains(h.Path, "{") {
			candidates = seen[h.Verb]
			templates[h.Verb] = append(templates[h.Verb], h.Path)
		}
		for _, p := range candidates {
			if Overlap(p, h.Path) {
				return fmt.Errorf("ambiguous registered HTTP route %s", h.Tag())
			}
		}
		seen[h.Verb] = append(seen[h.Verb], h.Path)
	}
	return nil
}

// RegisteredManifest 将同一实例的两类标签还原成完整登记。
func RegisteredManifest(tags []string) ([]RPC, []HTTPRoute, error) {
	methods, err := Registered(tags)
	if err != nil {
		return nil, nil, err
	}
	var routes []HTTPRoute
	for _, tag := range tags {
		if raw, ok := strings.CutPrefix(tag, "http="); ok {
			verb, rest, _ := strings.Cut(raw, " ")
			path, full, _ := strings.Cut(rest, " ")
			routes = append(routes, HTTPRoute{
				Verb:       verb,
				Path:       path,
				FullMethod: full,
			})
		}
	}
	SortHTTP(routes)
	return methods, routes, validateMappings(methods, routes)
}
