package descriptor

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fireflycore/go-control-contract/routing"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// Index 以完整 RPC 路径索引整个命名空间，不包含任何实例或服务归属。
type Index map[string]Method

// Method 保存协议定义的投递条件，HTTP 映射和幂等声明本身不授予访问权。
type Method struct {
	// 与运行时注册信息比较的签名。
	Signature string
	// 方法显式声明了幂等或只读。
	Idempotent bool
	// 主映射及附加映射。
	Routes []routing.HTTPRoute
	// 只在要求转码时报告不支持的 HTTP 注解，避免影响原生 gRPC。
	httpError error
}

// Read 读取固定摘要的完整 FileDescriptorSet，包括跨文件消息定义。
func Read(path, want string) (Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, routing.MaxDescriptorBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > routing.MaxDescriptorBytes || routing.Digest(data) != want {
		return nil, fmt.Errorf("invalid descriptor size or SHA-256")
	}
	var set descriptorpb.FileDescriptorSet
	if err = proto.Unmarshal(data, &set); err != nil {
		return nil, err
	}
	return Parse(&set)
}

// Parse 解析所有业务服务，拒绝重复定义和无法解析的依赖。
func Parse(set *descriptorpb.FileDescriptorSet) (Index, error) {
	files, err := protodesc.NewFiles(set)
	if err != nil {
		return nil, err
	}
	index := Index{}
	files.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		for i := 0; i < f.Services().Len(); i++ {
			s := f.Services().Get(i)
			for j := 0; j < s.Methods().Len(); j++ {
				m := s.Methods().Get(j)
				path := "/" + string(s.FullName()) + "/" + string(m.Name())
				opts, _ := m.Options().(*descriptorpb.MethodOptions)
				level := opts.GetIdempotencyLevel()
				item := Method{
					Signature:  Signature(m),
					Idempotent: level == descriptorpb.MethodOptions_IDEMPOTENT || level == descriptorpb.MethodOptions_NO_SIDE_EFFECTS,
				}
				if proto.HasExtension(opts, annotations.E_Http) {
					root := proto.GetExtension(opts, annotations.E_Http).(*annotations.HttpRule)
					for _, h := range append([]*annotations.HttpRule{root}, root.GetAdditionalBindings()...) {
						route := routing.HTTPRoute{FullMethod: path}
						switch p := h.GetPattern().(type) {
						case *annotations.HttpRule_Get:
							route.Verb, route.Path = "GET", p.Get
						case *annotations.HttpRule_Put:
							route.Verb, route.Path = "PUT", p.Put
						case *annotations.HttpRule_Post:
							route.Verb, route.Path = "POST", p.Post
						case *annotations.HttpRule_Delete:
							route.Verb, route.Path = "DELETE", p.Delete
						case *annotations.HttpRule_Patch:
							route.Verb, route.Path = "PATCH", p.Patch
						case *annotations.HttpRule_Custom:
							route.Verb, route.Path = p.Custom.GetKind(), p.Custom.GetPath()
						}
						if e := validateRoute(m, route, h != root && len(h.GetAdditionalBindings()) > 0); e != nil {
							item.httpError = e
						}
						item.Routes = append(item.Routes, route)
					}
				}
				index[path] = item
			}
		}
		return true
	})
	if len(index) == 0 {
		return nil, fmt.Errorf("descriptor has no RPCs")
	}
	return index, nil
}

// Signatures 只从已核验协议中提取获批方法，HTTP 映射必须与注解逐项一致。
func (idx Index) Signatures(a routing.Approval) (map[string]string, error) {
	out := map[string]string{}
	for _, path := range a.Methods() {
		m, ok := idx[path]
		if !ok {
			return nil, fmt.Errorf("undeclared method %s", path)
		}
		out[path] = m.Signature
	}
	for _, e := range a.External {
		if e.Verb != "" && idx[e.FullMethod].httpError != nil {
			return nil, idx[e.FullMethod].httpError
		}
		if e.Verb != "" && e.FullMethod != "" && !slices.Contains(idx[e.FullMethod].Routes, routing.HTTPRoute{Verb: e.Verb, Path: e.Path, FullMethod: e.FullMethod}) {
			return nil, fmt.Errorf("undeclared HTTP mapping %s %s", e.Verb, e.Path)
		}
	}
	return out, nil
}

// ValidateHTTP 校验交给转码器的整个文件，防止未授权映射干扰已批准的入口。
func (idx Index) ValidateHTTP() error {
	for _, m := range idx {
		if m.httpError != nil {
			return m.httpError
		}
	}
	return nil
}

func validateRoute(m protoreflect.MethodDescriptor, h routing.HTTPRoute, nested bool) error {
	if _, err := routing.PathPattern(h.Path); err != nil || h.Verb == "" || nested {
		return fmt.Errorf("%s: unsupported HTTP annotation %s %s", h.FullMethod, h.Verb, h.Path)
	}
	for part := range strings.SplitSeq(h.Path, "/") {
		if !strings.HasPrefix(part, "{") {
			continue
		}
		f := m.Input().Fields().ByName(protoreflect.Name(part[1 : len(part)-1]))
		if f == nil || f.IsList() || f.IsMap() || f.Message() != nil {
			return fmt.Errorf("%s: invalid path field %s", h.FullMethod, part)
		}
	}
	return nil
}
