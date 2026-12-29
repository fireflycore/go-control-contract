package descriptor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fireflycore/go-control-contract/routing"
	"google.golang.org/protobuf/proto"
	pb "google.golang.org/protobuf/types/descriptorpb"
)

// 自引用消息可终止遍历，嵌套字段变化也会影响签名。
func TestSignatureFollowsOnlyReferencedSchema(t *testing.T) {
	const get = "/demo.Service/Get"
	method := &pb.MethodDescriptorProto{Name: proto.String("Get"), InputType: proto.String(".demo.Payload"), OutputType: proto.String(".demo.Payload")}
	field := &pb.FieldDescriptorProto{Name: proto.String("value"), Number: proto.Int32(1), Type: pb.FieldDescriptorProto_TYPE_STRING.Enum()}
	service := &pb.ServiceDescriptorProto{Name: proto.String("Service"), Method: []*pb.MethodDescriptorProto{method}}
	file := &pb.FileDescriptorProto{Name: proto.String("demo.proto"), Package: proto.String("demo"), Syntax: proto.String("proto3"), Service: []*pb.ServiceDescriptorProto{service}, MessageType: []*pb.DescriptorProto{
		{Name: proto.String("Payload"), Field: []*pb.FieldDescriptorProto{{Name: proto.String("child"), Number: proto.Int32(1), Type: pb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: proto.String(".demo.Child")}}},
		{Name: proto.String("Child"), Field: []*pb.FieldDescriptorProto{field, {Name: proto.String("parent"), Number: proto.Int32(2), Type: pb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: proto.String(".demo.Payload")}}},
	}}
	set := &pb.FileDescriptorSet{File: []*pb.FileDescriptorProto{file}}
	parse := func() Method {
		t.Helper()
		idx, err := Parse(set)
		if err != nil {
			t.Fatal(err)
		}
		return idx[get]
	}
	initial := parse()
	if !routing.ValidDigest(initial.Signature) || initial.Idempotent {
		t.Fatal(initial)
	}
	other := proto.Clone(method).(*pb.MethodDescriptorProto)
	other.Name = proto.String("New")
	service.Method = append(service.Method, other)
	if parse().Signature != initial.Signature {
		t.Fatal("unrelated method changed signature")
	}
	field.Type = pb.FieldDescriptorProto_TYPE_INT32.Enum()
	if parse().Signature == initial.Signature {
		t.Fatal("nested field type ignored")
	}
	field.Type = pb.FieldDescriptorProto_TYPE_STRING.Enum()
	method.ServerStreaming = proto.Bool(true)
	if parse().Signature == initial.Signature {
		t.Fatal("streaming ignored")
	}
	method.ServerStreaming = nil
	method.Options = &pb.MethodOptions{IdempotencyLevel: pb.MethodOptions_IDEMPOTENT.Enum()}
	if got := parse(); !got.Idempotent || got.Signature == initial.Signature {
		t.Fatal("idempotency ignored")
	}
	raw, err := proto.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "demo.pb")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Read(path, routing.Digest([]byte("other"))); err == nil {
		t.Fatal("wrong pin accepted")
	}
	idx, err := Read(path, routing.Digest(raw))
	if err != nil {
		t.Fatal(err)
	}
	a := routing.Approval{InternalMethods: []string{get}}
	if a.CheckSignatures() == nil {
		t.Fatal("missing signature")
	}
	a.Signatures, err = idx.Signatures(a)
	if err != nil || a.CheckSignatures() != nil || len(a.Signatures) != 1 {
		t.Fatal(err, a)
	}
	a.Signatures["/demo.Service/New"] = idx["/demo.Service/New"].Signature
	if a.CheckSignatures() == nil {
		t.Fatal("unapproved signature")
	}
	if _, err = idx.Signatures(routing.Approval{InternalMethods: []string{"/demo.Service/Unknown"}}); err == nil {
		t.Fatal("unknown method")
	}
}
