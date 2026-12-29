# go-control-contract

Firefly CLI、业务 SDK、Sidecar 和 API Gateway 共用的 Go 契约库。模块使用 Go 1.27.3。`routing` 和 `agent` 只依赖标准库，`descriptor` 和 `preflight` 引用 Protobuf 及 Google API 注解。Consul 访问、S3 下载和 xDS 编译由各调用方负责。

## 从协议到实例登记

1. 协议仓构建整个命名空间的版本化 FileDescriptorSet。发布工具用 [descriptor.Read](descriptor/index.go) 核对原始 SHA-256，解析依赖、完整方法、幂等声明及 HTTP 映射。
2. 发布方核对环境与命名空间，从 [ServiceIdentity](routing/identity.go) 和应用 ID、上游协议生成部署绑定。`Binding.Digest()` 是其规范字节的 SHA-256。预置 `bindings/<摘要>` 不会授权任何方法。
3. 实例仅登记服务端实际提供的业务 RPC。SDK 和发布工具均用 [descriptor.Signature](descriptor/schema.go) 计算签名，覆盖方法名、流方向、幂等声明以及请求响应可达的消息和枚举。新增独立方法不改变原签名。字段增删等变化会隔离同名方法，即使变更可被 Protobuf 兼容读取。
4. 发布清单分别批准 `internal_methods` 与 `external`。`signatures` 仅覆盖获批 RPC 的并集。读取端核验 `ParseActive`、`ParseRelease` 和 `Approval.CheckBinding`，按实例的 `rpc=/package.Service/Method@签名` 标签选择端点。授权端点独立处理。

此次切换保留 `version: 2` 与现有根路径，旧格式不能与新格式混用。部署方须协调更换整组版本。

## 登记与发现

- SDK 和本机代理都调用 `ServiceNode.Validate`。环境、应用和实例标识须为合法的路径段。逻辑端口、业务监听端口和实例权重范围为 1 至 65535，管理端口额外允许 0 表示未配置。
- 主动探测默认使用登记地址和业务端口。覆盖地址时填写主机和数字端口，例如 `localhost:9090` 或 `[::1]:9090`，不附带协议或路径。
- [登记校验](routing/registration.go)由 CLI、Sidecar 和网关共用。先用 `Registration.LogicalPort` 检查同范围同应用的逻辑端口冲突，再用 `Registration.Matches` 核对完整身份、DNS、单播地址、真实端口、身份摘要、方法标签、TCP 和当前轮次与代次的租约。登记字段本身不能证明调用方身份。

## 联合预检

两个命令入口读取参数、启动配置并指定输入输出流。[Compiler.Handle](preflight/preflight.go) 处理 `describe` 和 `compile`。查询返回实际部署范围。编译先核对输入、订阅范围与审批，重新读取完整 Descriptor 核对每个获批方法的签名，再调用对应控制面的离线编译函数。只有编译通过才生成带角色、部署范围与输入摘要的回执。代理是否收到配置还需核对 xDS 回执。

两端按 `ext_authz.service_name` 和 `ext_authz.service_namespace` 定位授权目标。预检的 `Provider` 只传递服务名与命名空间。应用归属和逻辑端口取自经核验的部署绑定，登记须逐项匹配。

## 固定样本与本地验证

[部署身份样本](routing/testdata/)和[实例登记样本](agent/testdata/register.json)使用相同的 `binding_digest`。示例中的方法签名供测试固定编码。真实发布签名从描述文件生成。

```bash
go test -race -count=1 ./...
go vet ./...
```

## v2 外部入口

[routing.Entry](routing/entry.go) 表达 `services[].external[]`。只写 `host` 和 `full_method` 表示原生 gRPC。原生 HTTP 填 `host`、`http_method` 与静态 `path`。转码另填 `full_method`，须和 Descriptor 的 HTTP 映射完全一致。每项都是独立审批，`internal_methods` 只用于内部路由。没有外部入口时省略 `external`。

清单包含任何 gRPC 授权时都须带 `descriptor.ref` 和 `descriptor.sha256`。引用指向同命名空间下版本化或按摘要命名的 S3 对象。[MaxDescriptorBytes](routing/entry.go) 将单个描述文件限制为 100 MiB，CLI 下载和网关读取时都检查这个上限。公共模块验证引用和格式，入口控制面验证文件、依赖和注解。模板仅允许静态段和单段变量。相同 Host 及动词拒绝重叠，原生 gRPC 占用 POST 和完整方法路径。不同命名空间的 Host 归属由网关联合核对。

## 正式接入

从主分支发布本模块后，按正式版本升级各消费仓。使用 `GOWORK=off go list -m -json github.com/fireflycore/go-control-contract` 核对实际版本、校验和与来源。不要在消费仓提交本地路径替换。

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
