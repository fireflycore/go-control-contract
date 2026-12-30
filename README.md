# go-control-contract

Firefly CLI、业务 SDK、Sidecar 和 API Gateway 共用的 Go 契约库。模块使用 Go 1.27.3。`routing` 和 `agent` 只依赖标准库，`descriptor` 和 `preflight` 引用 Protobuf 及 Google API 注解。Consul 访问、S3 下载和 xDS 编译由各调用方负责。

## 自动范围的协议与实例登记

1. 业务仓在 `buf generate` 时按自己的 Proto 包生成 [静态方法表](manifest/catalog.go)。插件用 [descriptor.Signature](descriptor/schema.go) 计算包含流方向、幂等声明和可达消息、枚举的方法签名。导入的客户端协议不决定归属。
2. SDK 按 gRPC 服务端实际注册的方法查表，将 `methods`、`http_routes` 与 AppId、服务身份和 `binding_digest` 一起冻结，重连重放同一份登记。
3. 两端从同一条健康实例的 [RPC 和 HTTP 标签](routing/manifest.go) 恢复映射。逻辑身份冲突隔离整组，方法签名冲突撤下对应方法，同一方法只保留所有承载实例共同声明的 HTTP 映射。
4. 协议仓发布的 [Descriptor 指针](routing/current.go) 只引用本命名空间的不可变协议和 SHA-256。仅匹配已登记方法签名和注解的 HTTP 入口可转码。原生 gRPC 独立于协议下载。两类入口均由 Authz 授权。

未启用自动发现的命名空间继续使用 v2 的 `bindings`、`releases` 和 `active`。下文的联合预检与外部入口审批仅用于该兼容流程。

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
