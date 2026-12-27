package routing

import (
	"encoding/json"
	"slices"
	"strings"
)

// Marshal 生成确定性制品，排序时不修改调用方的切片。
func (c Capability) Marshal() ([]byte, error) {
	c.Methods, c.HTTPRoutes = sortedRoutes(c.Methods, c.HTTPRoutes)
	if err := c.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(c)
}

// Marshal 对服务及其两类授权的副本排序后编码，保证相同输入得到相同摘要。
func (r Release) Marshal() ([]byte, error) {
	r.Services = slices.Clone(r.Services)
	for i, a := range r.Services {
		r.Services[i].InternalMethods = slices.Clone(a.InternalMethods)
		slices.Sort(r.Services[i].InternalMethods)
		r.Services[i].External = slices.Clone(a.External)
		slices.SortFunc(r.Services[i].External, compareEntry)
	}
	slices.SortFunc(r.Services, func(a, b Approval) int { return strings.Compare(a.Binding.Service, b.Binding.Service) })
	if err := r.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// Marshal 按与发布对象相同的顺序编码构建能力。
func (c BuildCapability) Marshal() ([]byte, error) {
	c.Methods, c.HTTPRoutes = sortedRoutes(c.Methods, c.HTTPRoutes)
	if err := c.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(c)
}

// sortedRoutes 对切片副本排序，避免改变调用方的输入。
func sortedRoutes(methods []Method, routes []HTTPRoute) ([]Method, []HTTPRoute) {
	methods = slices.Clone(methods)
	routes = slices.Clone(routes)
	slices.SortFunc(methods, func(a, b Method) int { return strings.Compare(a.FullMethod, b.FullMethod) })
	slices.SortFunc(routes, func(a, b HTTPRoute) int { return strings.Compare(a.Verb+" "+a.Path, b.Verb+" "+b.Path) })
	return methods, routes
}
