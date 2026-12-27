// Package routing 定义第二版路由制品协议，只依赖标准库。
// 只有发布方可以变更发布记录。
package routing

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Version 标识当前路由能力和发布清单的编码版本。
const Version = 2

// Scope 限定一份生效指针能够影响的部署范围。
type Scope struct {
	// 环境标识，隔离不同环境下的同名服务。
	Env string `json:"env"`
	// 投递所在的集群。
	Cluster string `json:"cluster"`
	// 在环境和集群内独立发布的服务集合。
	Namespace string `json:"namespace"`
}

// Binding 声明逻辑服务身份，多实例共享同一个绑定。
type Binding struct {
	// 目标业务应用标识，授权服务也按相同方式声明归属。
	AppId string `json:"app_id"`
	// 命名空间内唯一的逻辑服务名。
	Service string `json:"service_name"`
	// 控制面访问上游所用的协议。
	Protocol string `json:"protocol"`
	// 内部访问的完整服务域名，不含端口。
	DNS string `json:"dns"`
	// 逻辑端口，实例实际监听端口由登记提供。
	Port int `json:"logical_port"`
}

// Method 描述制品实际提供的一个 gRPC 方法。
type Method struct {
	// 包含服务全名的完整方法路径。
	FullMethod string `json:"full_method"`
	// 由方法声明提供的幂等性信息，不自动开启重试。
	Idempotent bool `json:"idempotent"`
}

// HTTPRoute 记录制品具备的 HTTP 映射能力，不代表已批准对外开放。
type HTTPRoute struct {
	// 映射接受的 HTTP 动词。
	Verb string `json:"http_method"`
	// 静态路径或受支持的单段变量模板。
	Path string `json:"path"`
	// 映射指向的 gRPC 方法，纯 HTTP 服务为空。
	FullMethod string `json:"full_method,omitempty"`
}

// Capability 记录发布范围内已绑定逻辑服务身份的能力。
type Capability struct {
	// 能力制品协议版本。
	Version int `json:"version"`
	// 由发布方根据部署配置确定的服务身份。
	Binding Binding `json:"binding"`
	// 仅提供端点，不声明业务方法或 HTTP 映射。
	EndpointOnly bool `json:"endpoint_only"`
	// 构建提供的完整 gRPC 方法列表。
	Methods []Method `json:"methods"`
	// 制品提供的 HTTP 映射列表。
	HTTPRoutes []HTTPRoute `json:"http_routes"`
}

// Approval 分别记录内部方法授权和外部入口授权。
// 能力中列出的 HTTP 映射不会自动获得任一方向的访问权限。
type Approval struct {
	// 与批准能力完全相同的服务身份。
	Binding Binding `json:"binding"`
	// 已绑定服务身份的能力对象摘要，供部署独立下发。
	Digest string `json:"capability_digest"`
	// 允许在内部投递的完整方法路径。
	InternalMethods []string `json:"internal_methods"`
	// 独立批准的外部入口集合。
	External []Entry `json:"external,omitempty"`
}

// Release 定义一个发布范围内完整的服务授权集合。
type Release struct {
	// 发布清单协议版本。
	Version int `json:"version"`
	// 清单唯一适用的部署范围。
	Scope Scope `json:"scope"`
	// 每个逻辑服务至多一份有效授权。
	Services []Approval `json:"services"`
	// 存在 HTTP 转码入口时必须提供的描述文件引用。
	Descriptor *DescriptorRef `json:"descriptor,omitempty"`
}

// Active 将单调递增的发布代次指向不可变清单。
type Active struct {
	// 每次激活或回退都递增的代次。
	Generation uint64 `json:"generation"`
	// 本代生效清单的原始摘要。
	ReleaseDigest string `json:"release_digest"`
}

var (
	// segment 限制可安全拼入发布键的标识段。
	segment = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$")
	// dnsLabel 限定每段域名允许的字符与长度。
	dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	// digest 要求 SHA-256 使用固定长度的小写十六进制编码。
	digest = regexp.MustCompile("^[0-9a-f]{64}$")
	// fullMethod 限定完整 gRPC 方法路径的服务名和方法名。
	fullMethod = regexp.MustCompile(`^/([A-Za-z_][A-Za-z0-9_]*\.)*[A-Za-z_][A-Za-z0-9_]*/[A-Za-z_][A-Za-z0-9_]*$`)
	// httpPath 限定静态路径和单段参数的语法。
	httpPath = regexp.MustCompile(`^/([A-Za-z0-9._~-]+|\{[A-Za-z_][A-Za-z0-9_]*\})(/([A-Za-z0-9._~-]+|\{[A-Za-z_][A-Za-z0-9_]*\}))*$`)
)

// ValidSegment 判断标识能否作为单个发布键路径段。
func ValidSegment(s string) bool { return segment.MatchString(s) }

// ValidDigest 检查摘要的长度、大小写与字符集。
func ValidDigest(s string) bool { return digest.MatchString(s) }

// ValidMethod 只接受完整的 gRPC 方法路径。
func ValidMethod(s string) bool { return fullMethod.MatchString(s) }

// Valid 确保环境、集群、命名空间都可以用作独立路径段。
func (s Scope) Valid() bool {
	return ValidSegment(s.Env) && ValidSegment(s.Cluster) && ValidSegment(s.Namespace)
}

// Prefix 返回本范围独占的第二版发布键前缀。
func (s Scope) Prefix() string {
	return "firefly/routing/v2/" + s.Env + "/" + s.Cluster + "/" + s.Namespace + "/"
}

// Valid 核对应用、服务、端口、协议和内部域名。
func (b Binding) Valid() bool {
	if !ValidSegment(b.Service) || !ValidSegment(b.AppId) || b.Port < 1 || b.Port > 65535 ||
		(b.Protocol != "grpc" && b.Protocol != "http") {
		return false
	}
	return validDNS(b.DNS)
}

// Digest 对原始制品字节计算小写十六进制 SHA-256。
func Digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// decode 要求输入与规范编码逐字节一致。
// 拒绝重复键、大小写变体、多余字段和尾随内容，集合约束另行校验。
func decode(data []byte, want string, out any) error {
	if want != "" && Digest(data) != want {
		return errors.New("routing object digest mismatch")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return err
	}
	canonical, err := json.Marshal(out)
	if err != nil || !bytes.Equal(data, canonical) {
		return errors.New("noncanonical routing JSON")
	}
	return nil
}

// ParseActive 拒绝零代次、无效摘要及非规范指针。
func ParseActive(data []byte) (Active, error) {
	var a Active
	if err := decode(data, "", &a); err != nil {
		return Active{}, err
	}
	if a.Generation == 0 || !ValidDigest(a.ReleaseDigest) {
		return Active{}, errors.New("invalid active release")
	}
	return a, nil
}

// validate 检查清单版本、服务唯一性、授权排序和入口约束。
func (r Release) validate() error {
	if r.Version != Version || !r.Scope.Valid() || r.Services == nil {
		return errors.New("invalid release header or services")
	}
	domains := map[string]bool{}
	prev := ""
	for _, a := range r.Services {
		b := a.Binding
		if !b.Valid() || !ValidDigest(a.Digest) || prev >= b.Service || domains[b.DNS] || a.InternalMethods == nil {
			return fmt.Errorf("invalid, duplicate or unordered binding for %q", b.Service)
		}
		prev = b.Service
		domains[b.DNS] = true
		for i, m := range a.InternalMethods {
			if !ValidMethod(m) || (i > 0 && a.InternalMethods[i-1] >= m) || b.Protocol != "grpc" {
				return fmt.Errorf("invalid method approval for %q", b.Service)
			}
		}
	}
	return r.validateEntries()
}

// ParseRelease 核对原始摘要、范围及完整清单约束后返回发布对象。
func ParseRelease(data []byte, want string, scope Scope) (Release, error) {
	var r Release
	if !ValidDigest(want) {
		return r, errors.New("invalid release digest")
	}
	if err := decode(data, want, &r); err != nil {
		return Release{}, err
	}
	if r.Scope != scope {
		return Release{}, errors.New("release scope mismatch")
	}
	if err := r.validate(); err != nil {
		return Release{}, err
	}
	return r, nil
}

// validate 先验证发布身份，再按构建时的协议检查方法和映射。
func (c Capability) validate() error {
	if !c.Binding.Valid() {
		return errors.New("invalid capability binding")
	}
	return c.BuildCapability().validate()
}

// BuildCapability 提取可跨部署复用的能力，保留上游协议。
func (c Capability) BuildCapability() BuildCapability {
	return BuildCapability{
		Version:      c.Version,
		Protocol:     c.Binding.Protocol,
		EndpointOnly: c.EndpointOnly,
		Methods:      c.Methods,
		HTTPRoutes:   c.HTTPRoutes,
	}
}

// ParseCapability 核对原始摘要、逻辑绑定和方法集合。
func ParseCapability(data []byte, want string, binding Binding) (Capability, error) {
	var c Capability
	if !ValidDigest(want) {
		return c, errors.New("invalid capability digest")
	}
	if err := decode(data, want, &c); err != nil {
		return Capability{}, err
	}
	if c.Binding != binding {
		return Capability{}, errors.New("capability binding mismatch")
	}
	if err := c.validate(); err != nil {
		return Capability{}, err
	}
	return c, nil
}

// hasMethod 在已经按完整路径排序的能力中查找精确方法。
func (c Capability) hasMethod(path string) bool {
	_, ok := slices.BinarySearchFunc(c.Methods, path, func(m Method, target string) int {
		return strings.Compare(m.FullMethod, target)
	})
	return ok
}

// Check 核对审批与已解析能力的绑定、内部方法和外部入口。
// 读取制品时应先用 ParseCapability 核验摘要和排序。
func (a Approval) Check(c Capability) error {
	if a.Binding != c.Binding {
		return errors.New("approval binding mismatch")
	}
	for _, m := range a.InternalMethods {
		if !c.hasMethod(m) {
			return fmt.Errorf("undeclared method %q", m)
		}
	}
	for _, e := range a.External {
		if !e.Valid(c.Binding.Protocol) {
			return fmt.Errorf("invalid external grant: %+v", e)
		}
		if e.Verb == "" {
			if !c.hasMethod(e.FullMethod) {
				return fmt.Errorf("undeclared external method %q", e.FullMethod)
			}
		} else if !slices.Contains(c.HTTPRoutes, HTTPRoute{
			Verb:       e.Verb,
			Path:       e.Path,
			FullMethod: e.FullMethod,
		}) {
			return fmt.Errorf("undeclared external mapping: %+v", e)
		}
	}
	return nil
}
