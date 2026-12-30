// Package manifest 保存与业务 Go 包一起编译的 RPC 元数据。
// 声明仅供 SDK 查询，只有 gRPC 服务端实际注册的方法才会对外登记。
package manifest

import (
	"slices"
	"sync"

	"github.com/fireflycore/go-control-contract/routing"
)

// Method 由 protoc-gen-gateway-manifest 生成，与具体部署和调用权限无关。
type Method struct {
	// 完整方法路径与由输入输出协议计算的签名。
	RPC routing.RPC
	// 客户端是否发送请求流，登记时与 gRPC 服务信息核对。
	ClientStream bool
	// 服务端是否返回响应流。
	ServerStream bool
	// 方法声明的 HTTP 映射，空集合表示仅提供原生 gRPC。
	HTTP []routing.HTTPRoute
}

// 按完整方法路径索引生成代码在包初始化时登记的元数据。
var methods sync.Map

// Register 供生成代码在包初始化时调用，禁止静默覆盖同名方法。
func Register(m Method) {
	m.HTTP = slices.Clone(m.HTTP)
	if _, loaded := methods.LoadOrStore(m.RPC.Path, m); loaded {
		panic("duplicate generated method " + m.RPC.Path)
	}
}

// Lookup 返回独立副本，注册、重放和调用方之间不共享可变切片。
func Lookup(path string) (Method, bool) {
	v, ok := methods.Load(path)
	if !ok {
		return Method{}, false
	}
	m := v.(Method)
	m.HTTP = slices.Clone(m.HTTP)
	return m, true
}
