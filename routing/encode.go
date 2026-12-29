package routing

import (
	"encoding/json"
	"slices"
	"strings"
)

// Marshal 对服务及其两类授权的副本排序后编码，保证相同输入得到相同摘要。
func (r Release) Marshal() ([]byte, error) {
	r.Services = slices.Clone(r.Services)
	for i, a := range r.Services {
		r.Services[i].InternalMethods = slices.Clone(a.InternalMethods)
		slices.Sort(r.Services[i].InternalMethods)
		r.Services[i].External = slices.Clone(a.External)
		slices.SortFunc(r.Services[i].External, compareEntry)
	}
	slices.SortFunc(r.Services, func(a, b Approval) int { return strings.Compare(a.Binding.Service, b.Binding.Service) })
	if err := r.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}
