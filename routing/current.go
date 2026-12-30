package routing

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// DescriptorKey 保留命名空间已有的协议指针，与部署和路由授权无关。
func DescriptorKey(namespace string) string { return namespace + "/api-gateway/descriptor/current" }

// DescriptorCurrent 只描述不可变协议对象。历史指针中的 current_ref 不参与寻址。
type DescriptorCurrent struct {
	// 协议指针的数据格式标识。
	Schema string `json:"schema"`
	// 指针所属的产品命名空间。
	Namespace string `json:"namespace"`
	// 对应协议文件的三段数字版本，包含 v 前缀。
	Version string `json:"version"`
	// 同版本文件的对象地址和原始内容摘要。
	DescriptorRef
}

const (
	// DescriptorSchema 标识只包含转码协议引用的指针格式。
	DescriptorSchema = "firefly.api_gateway.descriptor.v1"
	// FirstDescriptorVersion 是命名空间首次发布协议时唯一允许的版本。
	FirstDescriptorVersion = "v0.0.1"
)

// descriptorVersion 统一校验项目配置、命令行覆盖值和协议指针，拒绝前导零和版本后缀。
func descriptorVersion(version string) ([3]uint64, bool) {
	var parts [3]uint64
	raw, ok := strings.CutPrefix(version, "v")
	if !ok {
		return parts, false
	}
	fields := strings.Split(raw, ".")
	if len(fields) != len(parts) {
		return parts, false
	}
	for i, field := range fields {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil || len(field) > 1 && field[0] == '0' {
			return parts, false
		}
		parts[i] = n
	}
	return parts, parts != [3]uint64{}
}

// ValidDescriptorVersion 接受已有的三段数字版本，首次发布和后续推进另行核对。
func ValidDescriptorVersion(version string) bool {
	_, ok := descriptorVersion(version)
	return ok
}

// ParseDescriptorCurrent 拒绝指向其他产品、可变文件或版本不一致的引用。
func ParseDescriptorCurrent(data []byte, namespace string) (DescriptorCurrent, error) {
	var d DescriptorCurrent
	if err := json.Unmarshal(data, &d); err != nil {
		return d, err
	}
	if d.Schema != DescriptorSchema || d.Namespace != namespace || !d.Valid(namespace) || !ValidDescriptorVersion(d.Version) || !strings.HasSuffix(d.Ref, "/"+d.Version+".pb") {
		return DescriptorCurrent{}, fmt.Errorf("invalid descriptor pointer for %s", namespace)
	}
	return d, nil
}

// Precedes 只允许同一命名空间沿用现有主次版本并将末位加一。
func (d DescriptorCurrent) Precedes(next DescriptorCurrent) bool {
	current, ok := descriptorVersion(d.Version)
	if !ok || d.Namespace != next.Namespace {
		return false
	}
	target, ok := descriptorVersion(next.Version)
	// 先排除零值再做减法，避免末位达到上限后回绕。
	return ok && target[0] == current[0] && target[1] == current[1] &&
		target[2] > 0 && target[2]-1 == current[2]
}
