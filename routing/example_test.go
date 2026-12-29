package routing_test

import (
	"fmt"
	"github.com/fireflycore/go-control-contract/routing"
)

// 部署身份独立于每次启动时确定的实际方法和监听端口。
func ExampleServiceIdentity_Binding() {
	svc := routing.ServiceIdentity{Name: "orders", Namespace: "demo", Type: "svc", ClusterDomain: "cluster.local", Port: 9090}
	binding := svc.Binding("orders-app", "grpc")
	fmt.Println(binding.DNS, binding.Digest())
	// Output: orders.demo.svc.cluster.local 48a7a9071fa65aa039a75332e16c00acccd9ebeb443d52b5cced4baf1dfdef1b
}
