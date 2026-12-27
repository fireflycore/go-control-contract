package agent

import (
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/fireflycore/go-control-contract/routing"
)

// Version 标识本机管理请求、回执与监听事件的协议版本。
const Version = 2

// MaxRequestBytes 限定单次管理请求的字节数，超限时拒绝解码。
const MaxRequestBytes = 64 << 10

// Header 携带每个写操作和归属查询所需的协议与会话信息。
type Header struct {
	// 客户端使用的管理协议版本。
	Version int `json:"version"`
	// 绑定当前代理进程与监听连接。
	Session
}

// ProtocolVersion 供通用解码器在分派命令前校验版本。
func (h Header) ProtocolVersion() int { return h.Version }

// Valid 核对代理身份、运行轮次和监听会话是否完整。
func (h Handshake) Valid() bool {
	return h.AgentId != "" && strings.TrimSpace(h.AgentId) == h.AgentId && routing.ValidSegment(h.AgentRunId) && routing.ValidSegment(h.SessionId)
}

// RegisterCommand 提交一个实例的完整登记信息。
type RegisterCommand struct {
	// 当前监听连接签发的命令头。
	Header
	// 同一实例重放时必须保持一致的节点内容。
	ServiceNode
}

// OwnershipCommand 查询实例是否仍由当前代理持有。
type OwnershipCommand struct {
	// 查询所用的协议版本和会话。
	Header
	// 待查询的应用与实例标识。
	NodeKey
}

// DrainCommand 请求停止接收新流量。
type DrainCommand struct {
	// 摘流命令所属的会话。
	Header
	// 目标实例、槽位代次和宽限期。
	DrainRequest
}

// DeregisterCommand 请求注销指定代次的实例。
type DeregisterCommand struct {
	// 注销命令所属的会话。
	Header
	// 目标实例与预期槽位代次。
	DeregisterRequest
}

// Envelope 统一描述管理接口的机器可读响应结构。
type Envelope[T any] struct {
	// 供客户端拒绝未知版本的响应。
	Version int `json:"version"`
	// Success 表示本次请求是否成功。
	Success bool `json:"success"`
	// Code 表示稳定可读的结果码。
	Code string `json:"code"`
	// Message 表示简短说明文本。
	Message string `json:"message,omitempty"`
	// Data 表示具体业务载荷。
	Data T `json:"data,omitempty"`
	// GeneratedAt 表示响应生成时间。
	GeneratedAt time.Time `json:"generated_at"`
}

// WatchEvent 描述 `/watch` SSE 输出的结构化事件载荷。
type WatchEvent struct {
	// 监听事件所属的协议版本。
	Version int `json:"version"`
	// 连接建立时提供的会话凭据。
	*Handshake
	// Event 表示事件类型，例如 connected、heartbeat。
	Event string `json:"event"`
	// Message 表示事件说明文本。
	Message string `json:"message,omitempty"`
	// Service 表示当前服务名。
	Service string `json:"service,omitempty"`
	// Status 表示当前 sidecar 运行态摘要。
	Status string `json:"status,omitempty"`
	// LifecycleState 表示当前生命周期阶段。
	LifecycleState string `json:"lifecycle_state,omitempty"`
	// Ready 表示当前 sidecar 主链是否 ready。
	Ready *bool `json:"ready,omitempty"`
	// GeneratedAt 表示事件生成时间。
	GeneratedAt time.Time `json:"generated_at"`
}

// Decode 拒绝重复键、大小写变体、未知字段和尾随数据。
// 解码错误可能携带会话信息，禁止原样返回。
func Decode[T any](data []byte) (T, error) {
	var value T
	if err := json.Unmarshal(data, &value, json.RejectUnknownMembers(true)); err != nil {
		var zero T
		return zero, errors.New("invalid management JSON")
	}
	return value, nil
}

// Valid 核对事件名称与载荷，并验证连接事件的握手信息。
func (e WatchEvent) Valid(name string) bool {
	if e.Version != Version || e.Event != name || e.GeneratedAt.IsZero() {
		return false
	}
	switch name {
	case "connected":
		return e.Handshake != nil && e.Handshake.Valid()
	case "heartbeat":
		return e.Handshake == nil && e.Ready == nil && e.LifecycleState == "" && e.Status == ""
	}
	return false
}
