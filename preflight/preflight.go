// Package preflight 定义发布工具与两个控制面编译器之间的本地协议。
// 协议不依赖常驻服务、Consul 凭证或 xDS 库。
package preflight

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/fireflycore/go-control-contract/descriptor"
	"github.com/fireflycore/go-control-contract/routing"
)

const (
	// Sidecar 标识内部路由预检程序。
	Sidecar = "sidecar"
	// Gateway 标识外部入口预检程序。
	Gateway = "gateway"
	// ActionDescribe 查询编译器从本机配置读取的部署范围。
	ActionDescribe = "describe"
	// ActionCompile 编译发布方提供的完整快照。
	ActionCompile = "compile"
	// MaxInput 限制单次预检请求的字节数。
	MaxInput = 64 << 20
)

// Provider 按服务名和命名空间定位授权上游，应用归属与逻辑端口取自已核验的清单。
type Provider struct {
	// 授权服务所在的命名空间，必须在控制面的订阅范围内。
	Namespace string
	// 清单中用于匹配授权上游的逻辑服务名。
	Service string
}

// Deployment 记录编译器从启动配置读取的实际部署范围。
type Deployment struct {
	// 当前部署的运行环境。
	Env string
	// 当前部署的流量投递集群。
	Cluster string
	// 读取清单及实例登记的 Consul 数据中心。
	Datacenter string
	// 本控制面订阅的命名空间。
	Namespaces []string
	// 本控制面要求的授权服务。
	Provider Provider
}

// Plan 将两端的实际部署约束绑定到同一批预检输入。
type Plan struct {
	// 内部路由编译器读取的部署参数。
	Sidecar Deployment
	// 入口网关编译器读取的部署参数。
	Gateway Deployment
}

// Namespace 保存一个命名空间的清单及其引用的证据。
type Namespace struct {
	// 目标代次或其他命名空间的生效指针。
	Active routing.Active
	// 与指针摘要匹配的清单。
	Release routing.Release
	// 以摘要索引的预置身份原文。
	Bindings map[string][]byte
	// 按逻辑服务名分组的健康登记。
	Endpoints map[string][]routing.Registration
	// 私有临时文件的路径，网关还会校验文件内容。
	DescriptorPath string
}

// Input 提供两端编译必须共同核验的发布事实。
type Input struct {
	// 本次使用的两份部署配置。
	Plan Plan
	// 准备变更的唯一发布范围。
	Target routing.Scope
	// 本次变更未新增投递目标，允许缺少健康实例。
	Withdrawal bool
	// 本轮实际参与编译的发布范围。
	Namespaces []Namespace
}

// Validate 校验目标订阅、数据中心和授权上游在两端是否一致。
func (p Plan) Validate(target routing.Scope) error {
	for _, d := range []Deployment{p.Sidecar, p.Gateway} {
		if !target.Valid() || d.Env != target.Env || d.Cluster != target.Cluster || !routing.ValidSegment(d.Datacenter) ||
			!routing.ValidSegment(d.Provider.Service) || !slices.Contains(d.Namespaces, d.Provider.Namespace) {
			return errors.New("invalid deployment scope or authorization identity")
		}
		seen := map[string]bool{}
		for _, ns := range d.Namespaces {
			if !routing.ValidSegment(ns) || seen[ns] {
				return fmt.Errorf("invalid or duplicate namespace %q", ns)
			}
			seen[ns] = true
		}
	}
	if p.Gateway.Provider != p.Sidecar.Provider || p.Sidecar.Datacenter != p.Gateway.Datacenter {
		return errors.New("control planes disagree on authorization identity or datacenter")
	}
	if !slices.Contains(p.Gateway.Namespaces, target.Namespace) && !slices.Contains(p.Sidecar.Namespaces, target.Namespace) {
		return errors.New("neither control plane subscribes to target")
	}
	return nil
}

// Matches 按命名空间和服务名定位清单里的授权服务。
func (p Provider) Matches(ns string, a routing.Approval) bool {
	return p.Namespace == ns && p.Service == a.Binding.Service
}

// Validate 校验两端编译器收到的原始制品、逐项授权和登记证据。
// 尚未激活的其他命名空间没有发布清单，无需伪造空记录。
func (in Input) Validate() error {
	if err := in.Plan.Validate(in.Target); err != nil {
		return err
	}
	seen := map[string]bool{}
	found := false
	provider := in.Plan.Gateway.Provider
	for _, n := range in.Namespaces {
		s := n.Release.Scope
		ns := s.Namespace
		side := slices.Contains(in.Plan.Sidecar.Namespaces, ns)
		gate := slices.Contains(in.Plan.Gateway.Namespaces, ns)
		if seen[ns] || !side && !gate || s.Cluster != in.Target.Cluster || s.Env != in.Target.Env || n.Active.Generation == 0 {
			return fmt.Errorf("invalid preflight scope %s", ns)
		}
		seen[ns] = true
		data, err := json.Marshal(n.Release)
		if err != nil {
			return err
		}
		if _, err = routing.ParseRelease(data, n.Active.ReleaseDigest, s); err != nil {
			return fmt.Errorf("%s: %w", ns, err)
		}
		for _, a := range n.Release.Services {
			b := a.Binding
			if err := a.CheckBinding(n.Bindings[a.Digest]); err != nil {
				return err
			}
			if s == in.Target && (!side && len(a.InternalMethods) > 0 || !gate && len(a.External) > 0) {
				return fmt.Errorf("no subscribed compiler for grants on %s.%s", b.Service, ns)
			}
			if provider.Matches(ns, a) {
				if b.Protocol != "grpc" || len(a.External) > 0 || len(a.InternalMethods) > 0 {
					return fmt.Errorf("invalid authorization provider or business grant on %s.%s", b.Service, ns)
				}
				found = true
				if !in.Withdrawal && len(n.Endpoints[b.Service]) == 0 {
					return errors.New("no passing authorization endpoint")
				}
			}
			for _, e := range n.Endpoints[b.Service] {
				if !e.Matches(s, b, a.Digest) {
					return fmt.Errorf("invalid endpoint for %s.%s", b.Service, ns)
				}
			}
		}
	}
	if !seen[in.Target.Namespace] || !in.Withdrawal && !found {
		return errors.New("missing target or authorization provider release")
	}
	return nil
}

// Reply 将编译器角色与本次请求绑定，摘要覆盖其他命名空间代次和端点证据。
// 只凭进程正常退出无法证明预检成功。
type Reply struct {
	// 生成回执的控制面角色。
	Plane string
	// 该编译器实际使用的部署参数。
	Deployment Deployment
	// 编译请求原始字节的摘要，查询部署信息时为空。
	Digest string
}

// Compiler 绑定控制面角色、实际部署范围和对应的离线编译逻辑。
type Compiler struct {
	// 负责内部路由或外部入口的控制面。
	Plane string
	// 当前编译器从启动配置读取的部署参数。
	Deployment Deployment
	// 只接收已通过公共协议校验的快照。
	Compile func(Input) error
}

// Handle 处理一次部署查询或编译请求。编译通过后才回传原始输入的摘要。
func (c Compiler) Handle(action string, input io.Reader, output io.Writer) error {
	if c.Plane != Sidecar && c.Plane != Gateway {
		return errors.New("unknown preflight plane")
	}
	reply := Reply{
		Plane:      c.Plane,
		Deployment: c.Deployment,
	}
	switch action {
	case ActionDescribe:
		// 查询只返回实际部署范围，不读取快照。
	case ActionCompile:
		raw, err := io.ReadAll(io.LimitReader(input, MaxInput+1))
		if err != nil {
			return err
		}
		if len(raw) > MaxInput {
			return errors.New("preflight input too large")
		}
		var in Input
		if err = json.Unmarshal(raw, &in); err != nil {
			return err
		}
		canonical, err := json.Marshal(in)
		if err != nil || !bytes.Equal(canonical, raw) {
			return errors.New("noncanonical preflight input")
		}
		want := in.Plan.Sidecar
		if c.Plane == Gateway {
			want = in.Plan.Gateway
		}
		if !c.Deployment.Equal(want) {
			return errors.New("deployment changed during preflight")
		}
		if err = in.Validate(); err != nil {
			return err
		}
		for _, ns := range in.Namespaces {
			if err = ns.VerifyDescriptor(); err != nil {
				return err
			}
		}
		if err = c.Compile(in); err != nil {
			return err
		}
		reply.Digest = routing.Digest(raw)
	default:
		return errors.New("expected describe or compile")
	}
	return json.NewEncoder(output).Encode(reply)
}

// Equal 比较部署范围、订阅列表和授权服务，防止预检中途换配置。
func (d Deployment) Equal(other Deployment) bool {
	return d.Env == other.Env && d.Cluster == other.Cluster && d.Datacenter == other.Datacenter && d.Provider == other.Provider && slices.Equal(d.Namespaces, other.Namespaces)
}

// VerifyDescriptor 独立复算本次获批方法的签名和 HTTP 映射，不接受实例提供的发布信息。
func (n Namespace) VerifyDescriptor() error {
	pin := n.Release.Descriptor
	if pin == nil {
		return nil
	}
	index, err := descriptor.Read(n.DescriptorPath, pin.SHA256)
	if err != nil {
		return err
	}
	for _, a := range n.Release.Services {
		signatures, err := index.Signatures(a)
		if err != nil {
			return err
		}
		if !maps.Equal(signatures, a.Signatures) {
			return fmt.Errorf("descriptor disagrees with %s", a.Binding.Service)
		}
	}
	return nil
}
