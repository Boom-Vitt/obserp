package agent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
)

const (
	MaxSubagentDepth    = 1
	MaxSubagentsPerTurn = 3
)

var (
	// ErrDelegationDepthExceeded blocks nested subagent spawning beyond depth 1.
	ErrDelegationDepthExceeded = errors.New("agent: subagent delegation depth limit exceeded")
	// ErrDelegationTurnBudgetExceeded caps spawned subagents per turn at 3.
	ErrDelegationTurnBudgetExceeded = errors.New("agent: subagent turn limit exceeded")
)

// DelegateRequest validates specialist ∩ callerEffective ∩ roleAuthorized ∩ readOnlyTools.
type DelegateRequest struct {
	Depth                int
	SpawnedThisTurn      int
	SpecialistTools      []string
	CallerEffectiveTools []string
	RoleAuthorizedTools  []string
	ToolRegistry         map[string]ToolSpec
}

// DelegationGrant contains the audited, strictly read-only tool intersection granted to a child.
type DelegationGrant struct {
	SubagentID   string
	AllowedTools []string
}

// AuthorizeDelegation computes the read-only intersection and assigns a SubagentID.
func AuthorizeDelegation(req DelegateRequest) (DelegationGrant, error) {
	if req.Depth >= MaxSubagentDepth {
		return DelegationGrant{}, ErrDelegationDepthExceeded
	}
	if req.SpawnedThisTurn >= MaxSubagentsPerTurn {
		return DelegationGrant{}, ErrDelegationTurnBudgetExceeded
	}

	callerSet := toSet(req.CallerEffectiveTools)
	roleSet := toSet(req.RoleAuthorizedTools)
	seen := make(map[string]struct{})
	var allowed []string

	for _, name := range req.SpecialistTools {
		if _, dup := seen[name]; dup {
			continue
		}
		if !callerSet[name] || !roleSet[name] {
			continue
		}
		spec, ok := req.ToolRegistry[name]
		// Subagents are strictly read-only: any non-CapReadOnly capability bit is stripped.
		if !ok || spec.Capability != CapReadOnly {
			continue
		}
		seen[name] = struct{}{}
		allowed = append(allowed, name)
	}
	sort.Strings(allowed)

	var idBytes [8]byte
	_, _ = rand.Read(idBytes[:])
	return DelegationGrant{
		SubagentID:   "sub_" + hex.EncodeToString(idBytes[:]),
		AllowedTools: allowed,
	}, nil
}

func toSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}
