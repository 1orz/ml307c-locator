package api

import (
	"encoding/json"
	"fmt"

	"github.com/ml307c/locsrv/internal/apperr"
	"github.com/ml307c/locsrv/internal/domain"
)

// paramSpec describes one allowed parameter of a downlink command.
type paramSpec struct {
	typ      string // "string" | "int" | "bool"
	min, max float64
	required bool
}

// cmdSpec is the server-side contract for a downlink command: which params are
// permitted (everything else is rejected) and the minimum role allowed to send it.
type cmdSpec struct {
	params  map[string]paramSpec
	minRole string
}

// allowedCommands is the whitelist. The frontend can only trigger what is listed
// here, with validated params — the server never relays arbitrary fields.
// Note: cellinfo/wifiscan for positioning are issued by deviceLocate (with a req
// nonce), not by the generic postCommand path, but remain listed for completeness.
var allowedCommands = map[string]cmdSpec{
	"cellinfo": {minRole: domain.RoleViewer},
	"wifiscan": {minRole: domain.RoleViewer},
	"gpsdiag":  {minRole: domain.RoleOperator},
	"reboot":   {minRole: domain.RoleOperator},
	"at": {
		minRole: domain.RoleSuperadmin,
		params: map[string]paramSpec{
			"at":  {typ: "string", required: true},
			"tmo": {typ: "int", min: 1, max: 5},
		},
	},
	// urltest: device-side HTTP reachability probe (does a Range 0-9 GET to the
	// given URL and acks ok/code/rc/why) — used to diagnose whether a device can
	// actually reach the OTA server before/independent of a real OTA upgrade.
	"urltest": {
		minRole: domain.RoleOperator,
		params: map[string]paramSpec{
			"url": {typ: "string", required: true},
		},
	},
	// sleep: put device into power-save. Server exposes ONLY P1 (mode=1); the
	// firmware also supports P2/P3 but they are intentionally not reachable here.
	// Optional sec = RTC auto-wake period while sleeping (device default if omitted).
	"sleep": {
		minRole: domain.RoleOperator,
		params: map[string]paramSpec{
			"mode": {typ: "int", min: 1, max: 1},
			"sec":  {typ: "int", min: 180, max: 604800}, // 汇报周期 3min ~ 7天
		},
	},
	// wake: force the device back to P0 (tracking) and open an active window.
	"wake": {minRole: domain.RoleOperator},
}

func roleRank(role string) int {
	switch role {
	case domain.RoleSuperadmin:
		return 3
	case domain.RoleAdmin:
		return 2
	case domain.RoleOperator:
		return 1
	case domain.RoleViewer:
		return 0
	}
	return -1
}

// validateCommand checks raw against the whitelist for the caller's role and
// returns the exact, sanitized payload to publish ({"cmd":..,<validated params>}).
// Unknown commands, missing/extra/ill-typed params, and insufficient role are
// reported as typed app errors.
func validateCommand(role string, raw map[string]json.RawMessage) (string, map[string]any, *apperr.E) {
	cmdRaw, ok := raw["cmd"]
	if !ok {
		return "", nil, apperr.MissingField.WithMessage("缺少 cmd 字段")
	}
	var cmd string
	if json.Unmarshal(cmdRaw, &cmd) != nil || cmd == "" {
		return "", nil, apperr.InvalidParam.WithDetail("cmd must be a non-empty string")
	}
	spec, ok := allowedCommands[cmd]
	if !ok {
		return "", nil, apperr.UnknownCommand.WithDetail("cmd=%q not in whitelist", cmd)
	}
	if roleRank(role) < roleRank(spec.minRole) {
		return "", nil, apperr.Forbidden.WithDetail("cmd=%q requires role>=%s", cmd, spec.minRole)
	}

	out := map[string]any{"cmd": cmd}
	for key, rawVal := range raw {
		if key == "cmd" {
			continue
		}
		ps, ok := spec.params[key]
		if !ok {
			return "", nil, apperr.CommandParamInvalid.WithDetail("unknown field %q for cmd %q", key, cmd)
		}
		val, err := validateParam(key, ps, rawVal)
		if err != nil {
			return "", nil, err
		}
		out[key] = val
	}
	for key, ps := range spec.params {
		if ps.required {
			if _, present := out[key]; !present {
				return "", nil, apperr.CommandParamInvalid.WithDetail("missing required field %q for cmd %q", key, cmd)
			}
		}
	}
	return cmd, out, nil
}

func validateParam(key string, ps paramSpec, rawVal json.RawMessage) (any, *apperr.E) {
	switch ps.typ {
	case "string":
		var s string
		if json.Unmarshal(rawVal, &s) != nil {
			return nil, apperr.CommandParamInvalid.WithDetail("%q must be a string", key)
		}
		return s, nil
	case "int":
		var n float64
		if json.Unmarshal(rawVal, &n) != nil {
			return nil, apperr.CommandParamInvalid.WithDetail("%q must be a number", key)
		}
		if (ps.min != 0 || ps.max != 0) && (n < ps.min || n > ps.max) {
			return nil, apperr.CommandParamInvalid.WithDetail("%q out of range [%g,%g]", key, ps.min, ps.max)
		}
		return int(n), nil
	case "bool":
		var b bool
		if json.Unmarshal(rawVal, &b) != nil {
			return nil, apperr.CommandParamInvalid.WithDetail("%q must be a boolean", key)
		}
		return b, nil
	}
	return nil, apperr.CommandParamInvalid.WithDetail("unsupported param type for %q", key)
}

// mustJSON marshals a validated command payload (never fails for plain maps).
func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("marshal command payload: %v", err))
	}
	return b
}
