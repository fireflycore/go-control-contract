package routing

import (
	"errors"
	"fmt"
	"strings"
)

// BuildCapability 描述随程序交付的接口能力，同一次构建可用于多个部署。
type BuildCapability struct {
	// 构建能力的编码版本。
	Version int `json:"version"`
	// 服务实现的上游协议，即使只提供端点也必须明确。
	Protocol string `json:"protocol"`
	// 仅提供端点时，方法和映射列表都必须为空。
	EndpointOnly bool `json:"endpoint_only"`
	// 服务实现的完整 gRPC 方法和幂等声明。
	Methods []Method `json:"methods"`
	// 接口定义提供的 HTTP 映射，外部开放范围由发布清单另行批准。
	HTTPRoutes []HTTPRoute `json:"http_routes"`
}

// ParseBuildCapability 严格校验构建原文，拒绝夹带部署身份或非规范编码。
func ParseBuildCapability(data []byte) (BuildCapability, error) {
	var c BuildCapability
	if err := decode(data, "", &c); err != nil {
		return BuildCapability{}, err
	}
	if err := c.validate(); err != nil {
		return BuildCapability{}, err
	}
	return c, nil
}

// Bind 将已解析的构建能力绑定到部署身份，禁止改变上游协议。
func (c BuildCapability) Bind(b Binding) (Capability, error) {
	if !b.Valid() || b.Protocol != c.Protocol {
		return Capability{}, errors.New("invalid binding or inconsistent capability protocol")
	}
	return Capability{
		Version:      c.Version,
		Binding:      b,
		EndpointOnly: c.EndpointOnly,
		Methods:      c.Methods,
		HTTPRoutes:   c.HTTPRoutes,
	}, nil
}

// validate 检查服务能力的排序、唯一性和端点模式约束。
func (c BuildCapability) validate() error {
	if c.Version != Version || (c.Protocol != "grpc" && c.Protocol != "http") || c.Methods == nil || c.HTTPRoutes == nil {
		return errors.New("invalid capability header or collections")
	}
	if c.EndpointOnly != (len(c.Methods) == 0 && len(c.HTTPRoutes) == 0) {
		return errors.New("endpoint_only must match empty capability")
	}
	methods := map[string]bool{}
	for i, m := range c.Methods {
		if c.Protocol != "grpc" || !ValidMethod(m.FullMethod) || (i > 0 && c.Methods[i-1].FullMethod >= m.FullMethod) {
			return fmt.Errorf("invalid or unordered method %q", m.FullMethod)
		}
		methods[m.FullMethod] = true
	}
	patterns := map[string]string{}
	last := ""
	for _, r := range c.HTTPRoutes {
		key := r.Verb + " " + r.Path
		if key <= last || !validHTTP(r.Verb, r.Path) {
			return fmt.Errorf("invalid or duplicate HTTP mapping %q", key)
		}
		if c.Protocol == "grpc" && !methods[r.FullMethod] || c.Protocol == "http" && (r.FullMethod != "" || strings.Contains(r.Path, "{")) {
			return fmt.Errorf("invalid HTTP target for %q", key)
		}
		// 仅参数名不同的模板仍会匹配相同请求。
		parts := strings.Split(r.Path, "/")
		for i, part := range parts {
			if strings.HasPrefix(part, "{") {
				parts[i] = "{}"
			}
		}
		pattern := r.Verb + " " + strings.Join(parts, "/")
		if prior, ok := patterns[pattern]; ok {
			return fmt.Errorf("conflicting HTTP mapping %s for %s and %s", pattern, prior, r.FullMethod)
		}
		patterns[pattern] = r.FullMethod
		last = key
	}
	return nil
}
