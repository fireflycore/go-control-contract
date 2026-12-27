package routing_test

import (
	"fmt"
	"os"

	"github.com/fireflycore/go-control-contract/routing"
)

// 同一份构建能力可以部署到不同环境。此处用订单服务的配置重建发布摘要。
func ExampleBuildCapability_Bind() {
	data, err := os.ReadFile("testdata/orders.build.json")
	if err != nil {
		panic(err)
	}
	build, err := routing.ParseBuildCapability(data)
	if err != nil {
		panic(err)
	}
	service := routing.ServiceIdentity{
		Name:          "orders",
		Type:          "svc",
		Namespace:     "demo",
		ClusterDomain: "cluster.local",
		Port:          9090,
	}
	capability, err := build.Bind(service.Binding("orders-app", build.Protocol))
	if err != nil {
		panic(err)
	}
	raw, err := capability.Marshal()
	if err != nil {
		panic(err)
	}
	fmt.Println(routing.Digest(raw))
	// Output:
	// b0de56f7d7323b11e2acc4d3259d741e9fcb3d819bbb3601d05fa9f353b40ed7
}
