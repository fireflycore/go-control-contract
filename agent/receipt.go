package agent

// ValidFailure 限制客户端收到错误后可以执行的操作。
// 仅在确认没有登记归属时才允许重新注册。
func ValidFailure(path string, status int, code string) bool {
	if path != "/register" && path != "/ownership" && path != "/drain" && path != "/deregister" {
		return false
	}
	switch status {
	case 202:
		return code == "registration_pending" && path != "/register" || code == "offline_pending" && (path == "/drain" || path == "/deregister")
	case 400:
		return code == "invalid_json" || code == "invalid_session" || code == "invalid_service_node"
	case 404:
		return code == "service_not_found" && path != "/register"
	case 409:
		return code == "stale_generation" || code == "stale_session" || code == "identity_conflict" || code == "service_inactive"
	case 503:
		return code == path[1:]+"_failed"
	}
	return false
}

// ValidState 检查本地生命周期与租约状态是否一致。
// 终态回执可以只保留应用和实例标识。
func (s LocalService) ValidState() bool {
	if s.SlotGeneration == 0 || s.AgentId == "" || s.AgentRunId == "" || s.Key().Validate() != nil {
		return false
	}
	if s.State == StateDeregistered {
		return s.LeaseStatus == LeaseStopped && s.RemoteConfirmed && s.OfflineAction == DeregisterAction
	}
	if s.Node.Validate() != nil {
		return false
	}
	if s.State == StateDraining {
		return s.LeaseStatus == LeaseStopped && (s.OfflineAction == DrainAction || (s.OfflineAction == DeregisterAction && !s.RemoteConfirmed))
	}
	if s.OfflineAction != "" || s.RemoteConfirmed {
		return false
	}
	switch s.State {
	case StateRegistering:
		return s.LeaseStatus == LeasePending
	case StateRegistered:
		return s.LeaseStatus == LeasePending || s.LeaseStatus == LeaseUnknown || s.LeaseStatus == LeaseConfirmed
	case StateServing:
		return s.LeaseStatus == LeaseConfirmed || s.LeaseStatus == LeaseUnknown
	case StateIsolated:
		return s.LeaseStatus == LeaseStopped
	}
	return false
}

// ValidFor 按接口和结果码校验回执状态，避免把待确认的下线当成完成。
func (s LocalService) ValidFor(path, code string) bool {
	if !s.ValidState() {
		return false
	}
	switch path {
	case "/register":
		return (code == "registered" && s.State == StateServing && s.LeaseStatus == LeaseConfirmed) || (code == "isolated" && s.State == StateIsolated)
	case "/ownership":
		return code == "ownership"
	case "/drain", "/deregister":
		if s.State == StateDeregistered {
			return code == "deregistered"
		}
		if s.State != StateDraining || "/"+string(s.OfflineAction) != path {
			return false
		}
		if s.RemoteConfirmed {
			return code == "draining"
		}
		return code == "offline_pending"
	}
	return false
}
