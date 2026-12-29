package routing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Bytes 返回不包含实例信息、凭据和接口清单的部署身份。
func (b Binding) Bytes() []byte {
	data, _ := json.Marshal(b)
	return data
}

// Digest 只标识部署身份，方法的实际投递资格由签名单独决定。
func (b Binding) Digest() string { return Digest(b.Bytes()) }

// CheckBinding 要求登记用的身份确实已由发布方预置，并与授权对象一致。
func (a Approval) CheckBinding(raw []byte) error {
	if !a.Binding.Valid() || !bytes.Equal(raw, a.Binding.Bytes()) || Digest(raw) != a.Digest {
		return fmt.Errorf("invalid staged binding for %q", a.Binding.Service)
	}
	return nil
}

// Methods 汇总两种方向已审批的 RPC，原生 HTTP 入口不产生 RPC。
func (a Approval) Methods() []string {
	out := slices.Clone(a.InternalMethods)
	for _, e := range a.External {
		if e.FullMethod != "" {
			out = append(out, e.FullMethod)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CheckSignatures 禁止登记自行扩大授权，缺失或多余签名都表示发布输入不一致。
func (a Approval) CheckSignatures() error {
	paths := a.Methods()
	if len(paths) != len(a.Signatures) {
		return fmt.Errorf("inconsistent RPC signatures for %s", a.Binding.Service)
	}
	for _, p := range paths {
		if !ValidDigest(a.Signatures[p]) {
			return fmt.Errorf("missing RPC signature for %s", p)
		}
	}
	return nil
}

// RPC 表示一个进程实际注册的业务方法和本地编译协议签名。
type RPC struct {
	// 完整 gRPC 方法名。
	Path string `json:"path"`
	// 请求、响应及流方向的签名。
	Signature string `json:"signature"`
}

// Tag 使用独立标签传递方法，避免把方法集合塞进有长度限制的单项元数据。
func (m RPC) Tag() string { return "rpc=" + m.Path + "@" + m.Signature }

// Registered 从 Consul 标签恢复方法并拒绝重复或畸形声明。
func Registered(tags []string) ([]RPC, error) {
	var methods []RPC
	for _, tag := range tags {
		raw, ok := strings.CutPrefix(tag, "rpc=")
		if !ok {
			continue
		}
		path, signature, _ := strings.Cut(raw, "@")
		methods = append(methods, RPC{Path: path, Signature: signature})
	}
	slices.SortFunc(methods, func(a, b RPC) int { return strings.Compare(a.Path, b.Path) })
	return methods, ValidateRPCs(methods)
}

// ValidateRPCs 登记和重放使用按完整路径唯一排序的列表。
func ValidateRPCs(methods []RPC) error {
	for i, m := range methods {
		if !ValidMethod(m.Path) || !ValidDigest(m.Signature) || i > 0 && methods[i-1].Path >= m.Path {
			return fmt.Errorf("invalid or duplicate registered RPC %q", m.Path)
		}
	}
	return nil
}
