# go-control-contract

Firefly 服务治理控制面的 Go 契约库。生成器、CLI、业务 SDK、Sidecar 和 API Gateway 共用这里的协议模型、编码和校验规则。模块只依赖 Go 标准库，无需部署。Consul 读写、S3 下载、连接重试、进程管理和 xDS 编译由各调用方负责。

模块路径为 `github.com/fireflycore/go-control-contract`，使用 Go 1.27.3。首个 Go 模块版本为 `v0.0.1`。管理和路由报文的协议版本保持 `version: 2`，与模块版本独立。

| 包 | 负责的规则 | 直接使用方 |
| --- | --- | --- |
| [routing](routing/protocol.go) | 服务身份、能力、审批、发布清单、生效指针和登记匹配 | 生成器、CLI、go-consul、sidecar-agent、api-gateway |
| [agent](agent/protocol.go) | 本机代理握手、心跳、管理命令、[实例状态](agent/types.go)和[回执](agent/receipt.go) | go-consul、sidecar-agent |
| [preflight](preflight/preflight.go) | 联合预检的部署范围、输入校验和回执 | CLI、Sidecar 和网关的离线编译器 |

## 从构建到登记

1. 生成器将上游协议、纯端点声明、方法和 HTTP 映射写入 [BuildCapability](routing/build.go)。同一份构建文件可以用于不同部署。
2. CLI 从部署配置读取应用标识、环境和 [ServiceIdentity](routing/identity.go)，核对环境与命名空间。服务名、命名空间、服务类型和集群域组成 DNS。CLI 将应用标识、服务名、协议、DNS 和逻辑端口绑定到构建能力，用 [Marshal](routing/encode.go) 生成规范字节，计算 SHA-256 得到 `capability_digest`。
3. SDK 按实际配置重建绑定后的能力，核对部署独立下发的摘要。实例编号、运行版本、监听端口和权重只随实例登记传递。代理核对节点实际声明的 DNS，不能用重新拼接的地址覆盖差异。
4. 发布清单按服务引用能力摘要，分别批准内部方法与外部入口。两端控制面按生效指针选择同一份清单，各自编译所负责的路由。

[订单服务示例](routing/example_test.go)从构建文件重建发布摘要。在模块根目录运行以下命令即可用固定样本验证这一流程。

```bash
go test -v ./routing -run '^ExampleBuildCapability_Bind$'
```

读取端先用 `ParseActive` 取得生效代次和清单摘要，再用 `ParseRelease` 核验清单和部署范围。对每一项审批，先把能力原文、审批摘要和绑定传给 `ParseCapability`，再调用 `Approval.Check` 检查获批方法和外部入口。单独调用 `Check` 不会核对原文字节的摘要。

## 登记与发现

- SDK 和本机代理都调用 `ServiceNode.Validate`。环境、应用和实例标识须为合法的路径段。逻辑端口、业务监听端口和实例权重范围为 1 至 65535，管理端口额外允许 0 表示未配置。
- 主动探测默认使用登记地址和业务端口。覆盖地址时填写主机和数字端口，例如 `localhost:9090` 或 `[::1]:9090`，不附带协议或路径。
- [登记校验](routing/registration.go)由 CLI、Sidecar 和网关共用。先用 `Registration.LogicalPort` 检查同范围同应用的逻辑端口冲突，再用 `Registration.Matches` 核对完整身份、DNS、单播地址、真实端口、能力摘要、TCP 和当前轮次与代次的租约。登记字段本身不能证明调用方身份。

## 联合预检

两个命令入口读取参数、启动配置并指定输入输出流。[Compiler.Handle](preflight/preflight.go) 处理 `describe` 和 `compile`。查询返回实际部署范围。编译先核对输入、订阅范围与审批，再调用对应控制面的离线编译函数。只有编译通过才生成带角色、部署范围与输入摘要的回执。代理是否收到配置还需核对 xDS 回执。

两端按 `ext_authz.service_name` 和 `ext_authz.service_namespace` 定位授权目标。预检的 `Provider` 只传递服务名与命名空间。应用归属和逻辑端口取自经能力核验的发布绑定，登记须逐项匹配。

## 固定样本与本地验证

- [路由样本](routing/testdata/)按原始字节比对。从 `orders.build.json` 绑定订单服务身份后，应得到 `orders.json`，其 SHA-256 必须等于 [register.json](agent/testdata/register.json) 和 [release.json](routing/testdata/release.json) 中订单服务的 `capability_digest`。纯端点样本为 `authz.build.json` 和 `authz.json`。清单摘要与 [active.json](routing/testdata/active.json) 中的 `release_digest` 一致。排序、空数组、字段顺序和尾部换行都会影响校验。
- [管理样本](agent/testdata/)按字段和行为比对。管理 JSON 允许常规空白，拒绝大小写变体、重复键、未知字段和尾随值。样本中的会话只用于测试。会话随单条 SSE 连接失效，实例代次只在同一运行轮次内可比较。

```bash
go test -race -count=1 ./...
go vet ./...
```

## v2 外部入口

[routing.Entry](routing/entry.go) 表达 `services[].external[]`。只写 `host` 和 `full_method` 表示原生 gRPC。原生 HTTP 填 `host`、`http_method` 与静态 `path`。转码另填 `full_method`，须和能力中的 HTTP 映射完全一致。每项都是独立审批，`internal_methods` 只用于内部路由。没有外部入口时省略 `external`，原内部样本的规范字节保持不变。

清单仅在包含转码入口时带 `descriptor.ref` 和 `descriptor.sha256`。引用指向同命名空间下版本化或按摘要命名的 S3 对象。[MaxDescriptorBytes](routing/entry.go) 将单个描述文件限制为 100 MiB，CLI 下载和网关读取时都检查这个上限。公共模块验证引用和格式，入口控制面验证文件、依赖和注解。模板仅允许静态段和单段变量。相同 Host 及动词拒绝重叠，原生 gRPC 占用 POST 和完整方法路径。不同命名空间的 Host 归属由网关联合核对。

## 首版接入

在消费工程的模块目录中固定契约版本。

```bash
go get github.com/fireflycore/go-control-contract@v0.0.1
go mod tidy
go mod verify
```

从本地联调切换到正式依赖时，先移除指向相邻源码目录的 `replace`，再用 `GOWORK=off go list -m -json github.com/fireflycore/go-control-contract` 核对实际解析的版本、校验和与来源。使用 go-layout 时，还需按模板的 `go.mod` 配套选择 go-micro 和 go-consul。

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
