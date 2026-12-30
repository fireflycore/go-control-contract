// Package agent 定义本机代理与 SDK 共享的管理协议。
package agent

import (
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fireflycore/go-control-contract/routing"
)

// ServiceState 表示本机服务实例在 agent 内部的生命周期状态。
type ServiceState string

const (
	// StateInit 表示服务尚未进入注册流程。
	StateInit ServiceState = "Init"
	// StateRegistering 表示登记写入结果未知，必须按原内容核对或重试。
	StateRegistering ServiceState = "Registering"
	// StateRegistered 表示 Consul 已接受登记，首次续租尚未确认。
	StateRegistered ServiceState = "Registered"
	// StateServing 表示本机登记和首次续租成功。投递资格还取决于发布清单和健康检查。
	StateServing ServiceState = "Serving"
	// StateIsolated 保留所有权，等待主动探测连续成功。
	StateIsolated ServiceState = "Isolated"
	// StateDraining 表示本机已接受不可逆下线意图，传播与业务排空需另行确认。
	StateDraining ServiceState = "Draining"
	// StateDeregistered 表示实例已经从注册中心移除。
	StateDeregistered ServiceState = "Deregistered"
)

// HealthCheckMode 表示本地主动健康探测方式。
type HealthCheckMode string

const (
	// HealthCheckModeAuto 表示根据协议自动选择探测方式。
	HealthCheckModeAuto HealthCheckMode = "auto"
	// HealthCheckModeTCP 表示使用 TCP 端口探测。
	HealthCheckModeTCP HealthCheckMode = "tcp"
	// HealthCheckModeHTTP 表示使用 HTTP GET 探测。
	HealthCheckModeHTTP HealthCheckMode = "http"
	// HealthCheckModeGRPC 表示使用 gRPC health check 协议探测。
	HealthCheckModeGRPC HealthCheckMode = "grpc"
	// HealthCheckModeOff 表示关闭独立主动探测。
	HealthCheckModeOff HealthCheckMode = "off"
)

// HealthCheckConfig 描述单个服务在 register 时可覆盖的主动探测参数。
type HealthCheckConfig struct {
	// Enabled 控制是否启用该服务的独立主动探测。
	Enabled *bool `json:"enabled,omitempty"`
	// Mode 表示主动探测方式，支持 auto、tcp、http、grpc、off。
	Mode HealthCheckMode `json:"mode,omitempty"`
	// Address 为 host:port，IPv6 地址用方括号包裹。留空时沿用登记地址和业务端口。
	Address string `json:"address,omitempty"`
	// Path 表示 HTTP 健康探测路径。
	Path string `json:"path,omitempty"`
	// Service 表示 gRPC health check 使用的 service 名称。
	Service string `json:"service,omitempty"`
}

// LocalServiceHealthState 表示本地主动探测的最近结果状态。
type LocalServiceHealthState string

const (
	// LocalServiceHealthUnknown 表示尚未执行过主动探测。
	LocalServiceHealthUnknown LocalServiceHealthState = "Unknown"
	// LocalServiceHealthHealthy 表示最近一次主动探测通过。
	LocalServiceHealthHealthy LocalServiceHealthState = "Healthy"
	// LocalServiceHealthUnhealthy 表示最近一次主动探测失败。
	LocalServiceHealthUnhealthy LocalServiceHealthState = "Unhealthy"
	// LocalServiceHealthDisabled 表示该服务未启用主动探测。
	LocalServiceHealthDisabled LocalServiceHealthState = "Disabled"
)

// LocalServiceHealth 描述某个本机服务最近的主动探测结果。
type LocalServiceHealth struct {
	// Enabled 表示该服务是否启用了主动探测。
	Enabled bool `json:"enabled"`
	// Mode 表示当前生效的主动探测方式。
	Mode HealthCheckMode `json:"mode,omitempty"`
	// Address 表示当前探测目标地址。
	Address string `json:"address,omitempty"`
	// State 表示最近一次探测结果状态。
	State LocalServiceHealthState `json:"state"`
	// ConsecutiveFailures 表示当前连续失败次数。
	ConsecutiveFailures int `json:"consecutive_failures"`
	// 连续探测成功次数，达到阈值后才能解除隔离。
	ConsecutiveSuccesses int `json:"consecutive_successes"`
	// 本机暂停该实例接流的原因。
	IsolationReason string `json:"isolation_reason,omitempty"`
	// LastCheckedAt 表示最近一次执行主动探测的时间。
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	// LastSuccessAt 表示最近一次探测成功时间。
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	// LastFailureAt 表示最近一次探测失败时间。
	LastFailureAt *time.Time `json:"last_failure_at,omitempty"`
	// LastError 表示最近一次探测失败原因。
	LastError string `json:"last_error,omitempty"`
	// LastAutoDrainAt 表示最近一次因探测失败触发自动摘流的时间。
	LastAutoDrainAt *time.Time `json:"last_auto_drain_at,omitempty"`
}

// Validate 校验单服务主动健康探测配置。
func (c HealthCheckConfig) Validate() error {
	// 先校验 mode 是否属于支持的枚举集合。
	switch normalized := HealthCheckMode(strings.ToLower(strings.TrimSpace(string(c.Mode)))); normalized {
	case "", HealthCheckModeAuto, HealthCheckModeTCP, HealthCheckModeHTTP, HealthCheckModeGRPC, HealthCheckModeOff:
	default:
		return fmt.Errorf("health_check.mode is invalid: %s", c.Mode)
	}
	// 默认地址由代理补齐，显式覆盖时必须同时提供主机和有效的数字端口。
	if address := strings.TrimSpace(c.Address); address != "" {
		host, port, err := net.SplitHostPort(address)
		if err != nil || host == "" || strings.ContainsAny(host, " /?#@\t\r\n") {
			return errors.New("health_check.address must be host:port")
		}
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return errors.New("health_check.address port must be in 1..65535")
		}
	}
	// HTTP 模式下若传入 path，则必须以 / 开头。
	if trimmed := strings.TrimSpace(c.Path); trimmed != "" && !strings.HasPrefix(trimmed, "/") {
		return fmt.Errorf("health_check.path is invalid: %s", c.Path)
	}
	return nil
}

// Session 由 watch 建连时签发。用于辨别过期请求，不能替代调用者认证。
type Session struct {
	// 代理每次启动生成的独立标识。
	AgentRunId string `json:"agent_run_id"`
	// 当前监听连接独有的会话标识。
	SessionId string `json:"session_id"`
}

// Handshake 关联宿主代理的稳定身份和本次连接。
type Handshake struct {
	// 本轮进程签发的临时会话。
	Session
	// 宿主代理的稳定标识，重启后仍可识别。
	AgentId string `json:"agent_id"`
}

// DefaultDrainGracePeriod 是 SDK 和本机代理共用的默认摘流宽限期。
const DefaultDrainGracePeriod = 20 * time.Second

// DrainRequest 表示摘流命令模型。
type DrainRequest struct {
	// 只摘流已确认的实例代次。
	SlotGeneration uint64 `json:"slot_generation"`
	// AppId 表示应用标识。
	AppId string `json:"app_id"`
	// AppInstanceId 表示业务服务实例标识。
	AppInstanceId string `json:"app_instance_id"`
	// GracePeriod 表示业务服务请求的摘流宽限期。
	GracePeriod string `json:"grace_period"`
}

// GracePeriodDuration 将用户输入的宽限期转换为 time.Duration。
func (r DrainRequest) GracePeriodDuration() (time.Duration, error) {
	grace := strings.TrimSpace(r.GracePeriod)
	if grace == "" {
		return DefaultDrainGracePeriod, nil
	}
	value, err := time.ParseDuration(grace)
	if err != nil {
		return 0, err
	}
	if value <= 0 {
		return 0, errors.New("grace_period must be greater than zero")
	}
	return value, nil
}

// Validate 校验 drain 请求关键字段。
func (r DrainRequest) Validate() error {
	if r.SlotGeneration == 0 {
		return errors.New("slot_generation must be positive")
	}
	if _, err := r.GracePeriodDuration(); err != nil {
		return err
	}
	return r.Key().Validate()
}

// Key 提取摘流目标的应用和实例标识。
func (r DrainRequest) Key() NodeKey {
	return NodeKey{
		AppId:         r.AppId,
		AppInstanceId: r.AppInstanceId,
	}
}

// DeregisterRequest 表示注销命令模型。
type DeregisterRequest struct {
	// 只注销已确认的实例代次。
	SlotGeneration uint64 `json:"slot_generation"`
	// AppId 表示应用标识。
	AppId string `json:"app_id"`
	// AppInstanceId 表示业务服务实例标识。
	AppInstanceId string `json:"app_instance_id"`
}

// Validate 校验强制注销请求。
func (r DeregisterRequest) Validate() error {
	if r.SlotGeneration == 0 {
		return errors.New("slot_generation must be positive")
	}
	return r.Key().Validate()
}

// Key 提取注销目标的应用和实例标识。
func (r DeregisterRequest) Key() NodeKey {
	return NodeKey{
		AppId:         r.AppId,
		AppInstanceId: r.AppInstanceId,
	}
}

// NodeKey 表示 sidecar-agent 在本机唯一定位一个业务节点的稳定键。
type NodeKey struct {
	// AppId 表示业务所属应用标识。
	AppId string `json:"app_id"`
	// AppInstanceId 表示业务服务自身提供的实例标识。
	AppInstanceId string `json:"app_instance_id"`
}

// Validate 校验 NodeKey 中的关键字段是否完整。
func (k NodeKey) Validate() error {
	if !routing.ValidSegment(k.AppId) {
		return errors.New("missing or invalid app_id")
	}
	if !routing.ValidSegment(k.AppInstanceId) {
		return errors.New("missing or invalid app_instance_id")
	}
	return nil
}

// String 把稳定键编码成统一字符串，便于 map 索引与调试日志复用。
func (k NodeKey) String() string {
	// 统一使用应用二元组，直接拼接可避免 fmt 带来的额外分配。
	return k.AppId + "|" + k.AppInstanceId
}

// LeaseStatus 描述本轮最近一次租约操作，不能替代 Consul 实时健康查询。
type LeaseStatus string

const (
	// LeasePending 表示登记后仍在等待首次确认。
	LeasePending LeaseStatus = "pending"
	// LeaseConfirmed 表示最近一次续租获得确认。
	LeaseConfirmed LeaseStatus = "confirmed"
	// LeaseUnknown 表示续租结果不确定，需要核对远端状态。
	LeaseUnknown LeaseStatus = "unknown"
	// LeaseStopped 表示代理已停止为该实例续租。
	LeaseStopped LeaseStatus = "stopped"
)

// OfflineAction 记录本机已经受理的下线意图。
type OfflineAction string

const (
	// DrainAction 停止接流并等待业务排空。
	DrainAction OfflineAction = "drain"
	// DeregisterAction 从注册中心移除实例。
	DeregisterAction OfflineAction = "deregister"
)

// LocalService 表示 agent 当前管理的本机服务实例状态。
type LocalService struct {
	// 最近一次本机租约操作的结果。
	LeaseStatus LeaseStatus `json:"lease_status"`
	// 非空表示已受理本地下线意图。RemoteConfirmed 只确认对应动作在 Consul 的结果。
	OfflineAction OfflineAction `json:"offline_action,omitempty"`
	// Consul 是否已确认对应的下线动作。
	RemoteConfirmed bool `json:"remote_confirmed"`
	// Node 保存当前正式接管的业务服务节点描述。
	Node ServiceNode `json:"node"`
	// AgentId 表示当前接管该实例的逻辑 agent 身份。
	AgentId string `json:"agent_id"`
	// AgentRunId 表示当前接管该实例的 agent 启动轮次。
	AgentRunId string `json:"agent_run_id"`
	// SlotGeneration 在本轮 agent 内单调递增，重放和续租沿用原代次。
	SlotGeneration uint64 `json:"slot_generation"`
	// Address 表示写入 Consul 的实例地址。
	Address string `json:"address"`
	// Zone 表示 agent 自动注入的机房或可用区。
	Zone string `json:"zone"`
	// LeaseCheckId 表示 agent 自身 TTL ownership 检查 Id。
	LeaseCheckId string `json:"lease_check_id"`
	// State 表示当前生命周期状态。
	State ServiceState `json:"state"`
	// RegisteredAt 表示首次注册时间。
	RegisteredAt time.Time `json:"registered_at"`
	// UpdatedAt 表示最近一次状态更新时间。
	UpdatedAt time.Time `json:"updated_at"`
	// DrainDeadline 表示当前摘流宽限截止时间。
	DrainDeadline *time.Time `json:"drain_deadline,omitempty"`
	// Health 表示最近一次本地主动探测结果。
	Health LocalServiceHealth `json:"health"`
}

// Key 返回当前本地服务在 sidecar 内部的稳定定位键。
func (s LocalService) Key() NodeKey {
	return s.Node.Key()
}

// Application 只包含登记所需的应用和实例信息，省略业务配置中的密钥。
type Application struct {
	// 与部署绑定核对的应用标识。
	Id string `json:"id"`
	// 实例所属的部署环境。
	Env string `json:"env"`
	// 用于观测与登记的应用名称。
	Name string `json:"name"`
	// 运行中的应用版本。
	Version string `json:"version"`
	// 本次进程实例的唯一标识。
	InstanceId string `json:"instance_id"`
}

// Kernel 说明业务进程使用的运行框架。
type Kernel struct {
	// 业务运行时语言。
	Language string `json:"language"`
	// 框架版本，用于定位实例差异。
	Version string `json:"version"`
}

// Service 在逻辑服务身份上增加实例的分流参数。
type Service struct {
	// 保持登记报文中 service 对象的字段平铺。
	routing.ServiceIdentity
	// 健康实例参与分流时的相对权重，范围为 1 至 65535。
	Weight uint `json:"weight"`
}

// ServiceNode 描述业务服务在裸机场景下的最小注册节点信息。
type ServiceNode struct {
	// 归属应用及本次启动的实例身份。
	App Application `json:"app"`
	// 实例使用的运行框架。
	Kernel Kernel `json:"kernel"`
	// 逻辑服务身份和实例权重。
	Service Service `json:"service"`

	// 与部署身份一致的上游协议，支持 grpc 和 http。
	Protocol string `json:"protocol"`
	// ServerPort 表示当前实例真实业务监听端口，Envoy EDS endpoint 使用该端口转发。
	ServerPort uint `json:"server_port"`
	// 管理端口，零表示未配置，不影响业务端口的投递。
	ManagedPort uint `json:"managed_port"`

	// 内部访问使用的不含端口的域名。
	DNS string `json:"dns"`
	// 实例启动时间，重放时保持不变。
	RunDate string `json:"run_date"`

	// 由 SDK 从服务身份计算，代理按命名空间的登记模式核验。
	BindingDigest string `json:"binding_digest"`
	// 本次进程启动后实际注册的方法，授权端点为空。
	Methods []routing.RPC `json:"methods,omitempty"`
	// HTTPRoutes 由对应 RPC 的编译期声明提供。
	HTTPRoutes []routing.HTTPRoute `json:"http_routes,omitempty"`
	// HealthCheck 表示业务侧为当前实例覆盖的主动探测配置。
	HealthCheck HealthCheckConfig `json:"health_check"`
}

// Validate 在 SDK 发起登记和代理写入目录之前按固定顺序核对节点。
func (n ServiceNode) Validate() error {
	if err := n.validateBinding(); err != nil {
		return err
	}
	if !routing.ValidSegment(n.App.Env) {
		return errors.New("missing or invalid app.env")
	}
	if strings.TrimSpace(n.App.Name) == "" {
		return errors.New("app.name is required")
	}
	if strings.TrimSpace(n.App.Version) == "" {
		return errors.New("app.version is required")
	}
	if strings.TrimSpace(n.Kernel.Language) == "" {
		return errors.New("kernel.language is required")
	}
	if strings.TrimSpace(n.Kernel.Version) == "" {
		return errors.New("kernel.version is required")
	}
	if n.ManagedPort > 65535 {
		return fmt.Errorf("managed_port is invalid: %d", n.ManagedPort)
	}
	if !routing.ValidDigest(n.BindingDigest) {
		return errors.New("invalid binding_digest")
	}
	if n.Protocol != "grpc" && (len(n.Methods) > 0 || len(n.HTTPRoutes) > 0) {
		return errors.New("RPC manifest requires grpc")
	}
	if err := routing.ValidateManifest(n.Methods, n.HTTPRoutes); err != nil {
		return err
	}
	return n.HealthCheck.Validate()
}

// Key 构造当前节点对应的本地稳定定位键。
func (n ServiceNode) Key() NodeKey {
	return NodeKey{
		AppId:         strings.TrimSpace(n.App.Id),
		AppInstanceId: strings.TrimSpace(n.App.InstanceId),
	}
}

// BuildDrainRequest 使用登记回执中的代次构造摘流命令。
func (s LocalService) BuildDrainRequest(gracePeriod string) DrainRequest {
	// 摘流命令统一由正式节点模型派生，避免不同模块自己拼字段。
	return DrainRequest{
		SlotGeneration: s.SlotGeneration,
		AppId:          s.Node.App.Id,
		AppInstanceId:  s.Node.App.InstanceId,
		GracePeriod:    gracePeriod,
	}
}

// BuildDeregisterRequest 使用登记回执中的代次构造注销命令。
func (s LocalService) BuildDeregisterRequest() DeregisterRequest {
	return DeregisterRequest{
		SlotGeneration: s.SlotGeneration,
		AppId:          s.Node.App.Id,
		AppInstanceId:  s.Node.App.InstanceId,
	}
}

// Binding 从登记信息构造供发布核对的逻辑绑定。
func (n ServiceNode) Binding() routing.Binding {
	return n.Service.BindingWithDNS(n.App.Id, n.Protocol, n.DNS)
}

// ValidBinding 用于发现阶段的身份和投递参数检查，登记时使用 Validate 核对完整节点。
func (n ServiceNode) ValidBinding() bool {
	return n.validateBinding() == nil
}

// validateBinding 使用登记原值，避免裁剪空白或重建 DNS 后掩盖身份差异。
func (n ServiceNode) validateBinding() error {
	if !routing.ValidSegment(n.App.Id) {
		return errors.New("missing or invalid app.id")
	}
	if !routing.ValidSegment(n.App.InstanceId) {
		return errors.New("missing or invalid app.instance_id")
	}
	if !routing.ValidSegment(n.Service.Namespace) {
		return errors.New("missing or invalid service.namespace")
	}
	if n.Service.Port == 0 || n.Service.Port > 65535 {
		return fmt.Errorf("service.port is invalid: %d", n.Service.Port)
	}
	if !n.Binding().Valid() {
		return errors.New("invalid service.name, protocol or dns")
	}
	if n.ServerPort == 0 || n.ServerPort > 65535 {
		return fmt.Errorf("server_port is invalid: %d", n.ServerPort)
	}
	if n.Service.Weight == 0 || n.Service.Weight > 65535 {
		return fmt.Errorf("service.weight is invalid: %d", n.Service.Weight)
	}
	return nil
}

// Clone 复制探测配置，防止调用方在登记后修改它。
func (n ServiceNode) Clone() ServiceNode {
	n.Methods = slices.Clone(n.Methods)
	n.HTTPRoutes = slices.Clone(n.HTTPRoutes)
	if n.HealthCheck.Enabled != nil {
		enabled := *n.HealthCheck.Enabled
		n.HealthCheck.Enabled = &enabled
	}
	return n
}

// Equal 比较完整登记内容，避免把身份变更误判为重放。
func (n ServiceNode) Equal(other ServiceNode) bool {
	return reflect.DeepEqual(n, other)
}
