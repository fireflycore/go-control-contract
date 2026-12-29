// Package descriptor 从完整协议和进程内已编译的定义生成一致的方法签名。
package descriptor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/fireflycore/go-control-contract/routing"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// Signature 只遍历一个 RPC 可达的消息和枚举。新增其他 RPC 不改变已有方法的投递资格。
// 字段号、类型、单选组、流方向等有差异时保守隔离，不依赖语言包名或源文件顺序。
func Signature(m protoreflect.MethodDescriptor) string {
	var b strings.Builder
	opts, _ := m.Options().(*descriptorpb.MethodOptions)
	fmt.Fprintf(&b, "%s %d %t %t %s %s\n", m.FullName(), opts.GetIdempotencyLevel(), m.IsStreamingClient(), m.IsStreamingServer(), m.Input().FullName(), m.Output().FullName())
	seen := map[protoreflect.FullName]bool{}
	var visit func(protoreflect.MessageDescriptor)
	visit = func(msg protoreflect.MessageDescriptor) {
		if seen[msg.FullName()] {
			return
		}
		seen[msg.FullName()] = true
		fmt.Fprintf(&b, "message %s %t\n", msg.FullName(), msg.IsMapEntry())
		fields := msg.Fields()
		numbers := make([]protoreflect.FieldNumber, fields.Len())
		for i := range numbers {
			numbers[i] = fields.Get(i).Number()
		}
		slices.Sort(numbers)
		for _, num := range numbers {
			f := fields.ByNumber(num)
			var oneof protoreflect.Name
			if o := f.ContainingOneof(); o != nil {
				oneof = o.Name()
			}
			fmt.Fprintf(&b, "%s %d %s %s %t %q %q %q\n", f.FullName(), num, f.Kind(), f.Cardinality(), f.HasPresence(), oneof, f.JSONName(), f.Default().String())
			if child := f.Message(); child != nil {
				fmt.Fprintf(&b, "type %s\n", child.FullName())
				visit(child)
			}
			if e := f.Enum(); e != nil {
				fmt.Fprintf(&b, "enum %s %t\n", e.FullName(), e.IsClosed())
				if !seen[e.FullName()] {
					seen[e.FullName()] = true
					for i := 0; i < e.Values().Len(); i++ {
						value := e.Values().Get(i)
						fmt.Fprintf(&b, "%s %d\n", value.Name(), value.Number())
					}
				}
			}
		}
	}
	visit(m.Input())
	visit(m.Output())
	return routing.Digest([]byte(b.String()))
}
