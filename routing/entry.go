package routing

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Entry 表示单条外部入口授权，仅原生 gRPC 同时省略动词和路径。
type Entry struct {
	// 入口精确匹配的域名，不含端口。
	Host string `json:"host"`
	// 对外 HTTP 动词，原生 gRPC 留空。
	Verb string `json:"http_method,omitempty"`
	// 静态路径或单段变量模板。
	Path string `json:"path,omitempty"`
	// 实际投递的完整 gRPC 方法，原生 HTTP 留空。
	FullMethod string `json:"full_method,omitempty"`
}

// MaxDescriptorBytes 限制单份 Protobuf 描述文件的原始字节数，发布和网关读取时均须核对。
const MaxDescriptorBytes = 100 << 20

// DescriptorRef 锁定命名空间内获批 RPC 和转码所用的描述文件。
type DescriptorRef struct {
	// 带命名空间和版本的 S3 对象地址。
	Ref string `json:"ref"`
	// 原始描述文件字节的 SHA-256 摘要。
	SHA256 string `json:"sha256"`
}

// versionedPB 限定可用于不可变对象名的版本格式。
var versionedPB = regexp.MustCompile(`^v?[0-9]+[.][0-9]+[.][0-9]+([-+][a-zA-Z0-9._-]+)?[.]pb$`)

// Valid 只接受发布工具规定的命名空间版本化对象路径。
// 拒绝可变别名、其他来源与任意对象路径。
func (d DescriptorRef) Valid(namespace string) bool {
	tail, ok := strings.CutPrefix(d.Ref, "s3://")
	p := strings.Split(tail, "/")
	return ok && ValidSegment(namespace) && ValidDigest(d.SHA256) && len(p) == 3 && validDNS(p[0]) && p[1] == namespace && (versionedPB.MatchString(p[2]) || p[2] == d.SHA256+".pb")
}

// ValidHost 校验网关的精确域名，拒绝端口、通配符和空标签。
func ValidHost(host string) bool { return validDNS(host) }

// validDNS 逐段校验域名标签和完整长度。
func validDNS(host string) bool {
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// compareEntry 固定入口授权的排序顺序，保证编码稳定。
func compareEntry(a, b Entry) int {
	return cmp.Or(strings.Compare(a.Host, b.Host), strings.Compare(a.Verb, b.Verb), strings.Compare(a.Path, b.Path), strings.Compare(a.FullMethod, b.FullMethod))
}

// PathPattern 把受支持的 Google HTTP 模板编译成全路径 RE2 表达式。
// 变量只允许非保留字符，禁止匹配点路径段。
func PathPattern(path string) (string, error) {
	if !httpPath.MatchString(path) {
		return "", fmt.Errorf("invalid HTTP path %q", path)
	}
	parts := strings.Split(path, "/")
	seen := map[string]bool{}
	for i, s := range parts {
		switch {
		case s == "." || s == ".." || seen[s]:
			return "", fmt.Errorf("invalid segment %q in %s", s, path)
		case strings.HasPrefix(s, "{"):
			seen[s] = true
			parts[i] = `(?:[A-Za-z0-9_~-]|[A-Za-z0-9._~-]{2}[A-Za-z0-9._~-]+|[A-Za-z0-9_~-][A-Za-z0-9._~-]|[.][A-Za-z0-9_~-])`
		default:
			parts[i] = regexp.QuoteMeta(s)
		}
	}
	return "^" + strings.Join(parts, "/") + "$", nil
}

// Overlap 判断路径是否有交集，覆盖变量与字面量交错的情况。
func Overlap(a, b string) bool {
	for {
		x, restA, moreA := strings.Cut(a, "/")
		y, restB, moreB := strings.Cut(b, "/")
		if moreA != moreB || x != y && !strings.HasPrefix(x, "{") && !strings.HasPrefix(y, "{") {
			return false
		}
		if !moreA {
			return true
		}
		a = restA
		b = restB
	}
}

// Match 将原生 gRPC 归一为 POST 和完整方法路径。
func (e Entry) Match() (string, string) {
	if e.Verb == "" {
		return "POST", e.FullMethod
	}
	return e.Verb, e.Path
}

// validHTTP 检查支持的 HTTP 动词和路径模板。
func validHTTP(verb, path string) bool {
	if !slices.Contains([]string{"GET", "PUT", "DELETE", "POST", "PATCH", "HEAD", "OPTIONS"}, verb) {
		return false
	}
	_, err := PathPattern(path)
	return err == nil
}

// Valid 按上游协议核对域名、请求匹配条件和转发目标。
func (e Entry) Valid(protocol string) bool {
	if !validDNS(e.Host) {
		return false
	}
	if e.Verb == "" {
		return protocol == "grpc" && e.Path == "" && ValidMethod(e.FullMethod)
	}
	return validHTTP(e.Verb, e.Path) && (protocol == "grpc" && ValidMethod(e.FullMethod) || protocol == "http" && e.FullMethod == "" && !strings.Contains(e.Path, "{"))
}

// validateEntries 校验入口归属和匹配冲突，确保转码引用与实际需求一致。
func (r Release) validateEntries() error {
	type source struct {
		// 已占用该入口的服务名，供冲突时定位。
		service string
		// 归一后的匹配路径，用于检查路径模板是否重叠。
		path string
	}
	groups := map[[2]string][]source{}
	needsDescriptor := false
	for _, a := range r.Services {
		needsDescriptor = needsDescriptor || len(a.InternalMethods) > 0
		for i, e := range a.External {
			if !e.Valid(a.Binding.Protocol) || i > 0 && compareEntry(a.External[i-1], e) >= 0 {
				return fmt.Errorf("invalid, duplicate or unordered external grant for %s: %+v", a.Binding.Service, e)
			}
			verb, path := e.Match()
			key := [2]string{e.Host, verb}
			for _, prior := range groups[key] {
				if Overlap(prior.path, path) {
					return fmt.Errorf("ambiguous %s %s: %s %s and %s %s", e.Host, verb, prior.service, prior.path, a.Binding.Service, path)
				}
			}
			groups[key] = append(groups[key], source{
				service: a.Binding.Service,
				path:    path,
			})
			needsDescriptor = needsDescriptor || e.FullMethod != ""
		}
	}
	if needsDescriptor && r.Descriptor == nil || r.Descriptor != nil && !r.Descriptor.Valid(r.Scope.Namespace) {
		return fmt.Errorf("expected one versioned namespace descriptor and SHA-256 for gRPC grants")
	}
	return nil
}
