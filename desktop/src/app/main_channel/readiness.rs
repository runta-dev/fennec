//! FEN-609: detect when no cloud agent or model is configured, so the channel
//! stops showing the infinite typing bubble and guides the person to sign in
//! or choose a model in the menu bar (consistent with FEN-596).

use serde_json::Value;

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(in crate::app) enum AgentReadiness {
    /// At least one agent/model is configured, or readiness is not yet known
    /// (cloud computer preparing, offline, or daemon unavailable).
    #[default]
    ReadyOrUnknown,
    /// No agent is signed in / configured on the cloud computer.
    SignInRequired,
    /// An agent is signed in / selected, but no agent has a usable model yet
    /// (`model_selection_required` / `model_unavailable`, matching FEN-596).
    ModelSelectionRequired { agent: String },
}

impl AgentReadiness {
    pub(in crate::app) fn is_blocked(&self) -> bool {
        !matches!(self, Self::ReadyOrUnknown)
    }
}

/// Derives channel agent readiness from the Mac daemon's `state.get` response.
pub(in crate::app) fn parse_agent_readiness(state: &Value) -> AgentReadiness {
    let account_status = state["account"]["status"].as_str().unwrap_or("");
    if account_status != "authorized" && account_status != "paired" {
        return AgentReadiness::ReadyOrUnknown;
    }

    let runtime = &state["runtime"];
    let stage = runtime["stage"]
        .as_str()
        .filter(|s| !s.is_empty())
        .or_else(|| runtime["preparation"]["stage"].as_str().filter(|s| !s.is_empty()))
        .or_else(|| runtime["events"]["runtime_progress"]["stage"].as_str().filter(|s| !s.is_empty()))
        .unwrap_or("");
    if !matches!(stage, "ready" | "agents_installed") {
        return AgentReadiness::ReadyOrUnknown;
    }

    let services = &state["services"];
    if services["active"]
        .as_array()
        .is_some_and(|active| active.iter().any(|item| item.as_str().is_some_and(|s| !s.is_empty())))
    {
        return AgentReadiness::ReadyOrUnknown;
    }

    let selected: Vec<&str> = services["selected"]
        .as_array()
        .map(|items| items.iter().filter_map(Value::as_str).filter(|s| !s.is_empty()).collect())
        .unwrap_or_default();

    let routes = parse_routes(&runtime["events"]["route_results"]["results"]);
    if routes.iter().any(|(_, status)| status == "configured") {
        return AgentReadiness::ReadyOrUnknown;
    }

    let needs_model: Vec<&str> = routes
        .iter()
        .filter(|(_, status)| matches!(status.as_str(), "model_selection_required" | "model_unavailable"))
        .map(|(agent, _)| agent.as_str())
        .collect();
    if !needs_model.is_empty() {
        if let Some(agent) = needs_model.iter().find(|agent| selected.contains(agent)) {
            return AgentReadiness::ModelSelectionRequired { agent: (*agent).to_owned() };
        }
        for preferred in ["claude", "codex"] {
            if needs_model.contains(&preferred) {
                return AgentReadiness::ModelSelectionRequired { agent: preferred.to_owned() };
            }
        }
        return AgentReadiness::ModelSelectionRequired { agent: needs_model[0].to_owned() };
    }

    let selection_known = services["selection_known"].as_bool().unwrap_or(false);
    if !routes.is_empty() || (stage == "ready" && selection_known) {
        return AgentReadiness::SignInRequired;
    }

    AgentReadiness::ReadyOrUnknown
}

/// FEN-1065: the Mac can't reach the cloud computer right now (`offline`,
/// `unreachable`, or the `connecting` a dropped link reads as). Readiness
/// then says nothing new, so the caller keeps what it last knew instead of
/// trading the sign-in hint for typing dots for the whole outage.
pub(in crate::app) fn runtime_unreachable(state: &Value) -> bool {
    matches!(
        state["runtime"]["stage"].as_str().unwrap_or(""),
        "offline" | "unreachable" | "connecting" | "reconnecting"
    )
}

fn parse_routes(raw: &Value) -> Vec<(String, String)> {
    let parsed: Option<Value> = match raw {
        Value::String(text) if !text.trim().is_empty() => serde_json::from_str(text).ok(),
        Value::Array(_) => Some(raw.clone()),
        _ => None,
    };
    let Some(Value::Array(items)) = parsed else {
        return Vec::new();
    };
    items
        .into_iter()
        .filter_map(|item| {
            let agent = item["agent"].as_str()?.trim().to_owned();
            let status = item["status"].as_str()?.trim().to_owned();
            if agent.is_empty() || status.is_empty() {
                None
            } else {
                Some((agent, status))
            }
        })
        .collect()
}

/// Asks the Fennec menu bar app to open on the Agents tab, and when `agent`
/// is given, expand that agent's row to its model picker (FEN-596 / FEN-609).
#[cfg(target_os = "macos")]
pub(in crate::app) fn open_menubar_panel(agent: Option<&str>) {
    use objc2::runtime::{AnyObject, Bool};
    use objc2::{class, msg_send};
    use objc2_foundation::NSString;

    unsafe {
        let center: *mut AnyObject = msg_send![class!(NSDistributedNotificationCenter), defaultCenter];
        if center.is_null() {
            return;
        }
        let name = NSString::from_str("com.runta.fennec.open-panel");
        let object = agent.filter(|s| !s.is_empty()).map(NSString::from_str);
        let obj_ptr: *const NSString = object.as_deref().map_or(std::ptr::null(), |s| s);
        let user_info: *const AnyObject = std::ptr::null();
        let _: () = msg_send![
            center,
            postNotificationName: &*name,
            object: obj_ptr,
            userInfo: user_info,
            deliverImmediately: Bool::YES
        ];
    }
}

#[cfg(not(target_os = "macos"))]
pub(in crate::app) fn open_menubar_panel(_agent: Option<&str>) {}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn preparing_or_signed_out_is_unknown() {
        let preparing = json!({
            "account": {"status": "authorized"},
            "runtime": {"stage": "allocating"},
            "services": {"active": [], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&preparing), AgentReadiness::ReadyOrUnknown);

        let signed_out = json!({
            "account": {"status": "signed_out"},
            "runtime": {"stage": "ready"},
            "services": {"active": [], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&signed_out), AgentReadiness::ReadyOrUnknown);
    }

    #[test]
    fn offline_runtime_is_unreachable() {
        for stage in ["offline", "unreachable", "connecting", "reconnecting"] {
            assert!(runtime_unreachable(&json!({"runtime": {"stage": stage}})), "{stage}");
        }
        for stage in ["ready", "agents_installed", "allocating", ""] {
            assert!(!runtime_unreachable(&json!({"runtime": {"stage": stage}})), "{stage}");
        }
    }

    #[test]
    fn configured_route_or_active_agent_is_ready() {
        let configured = json!({
            "account": {"status": "authorized"},
            "runtime": {
                "stage": "ready",
                "events": {
                    "route_results": {
                        "results": r#"[{"agent":"claude","status":"configured"},{"agent":"codex","status":"model_selection_required"}]"#
                    }
                }
            },
            "services": {"active": [], "selected": ["codex"], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&configured), AgentReadiness::ReadyOrUnknown);

        let active = json!({
            "account": {"status": "authorized"},
            "runtime": {"stage": "ready"},
            "services": {"active": ["claude"], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&active), AgentReadiness::ReadyOrUnknown);
    }

    #[test]
    fn fresh_cloud_without_signed_in_agent_requires_sign_in() {
        let state = json!({
            "account": {"status": "authorized"},
            "runtime": {
                "stage": "ready",
                "events": {
                    "route_results": {
                        "results": r#"[{"agent":"claude","status":"credentials_required"},{"agent":"codex","status":"credentials_required"}]"#
                    }
                }
            },
            "services": {"active": [], "selected": [], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&state), AgentReadiness::SignInRequired);

        let empty_ready = json!({
            "account": {"status": "authorized"},
            "runtime": {"stage": "ready"},
            "services": {"active": [], "selected": [], "selection_known": true}
        });
        assert_eq!(parse_agent_readiness(&empty_ready), AgentReadiness::SignInRequired);
    }

    #[test]
    fn missing_model_prefers_selected_agent() {
        let state = json!({
            "account": {"status": "authorized"},
            "runtime": {
                "stage": "agents_installed",
                "events": {
                    "route_results": {
                        "results": r#"[{"agent":"claude","status":"model_selection_required"},{"agent":"codex","status":"model_selection_required"}]"#
                    }
                }
            },
            "services": {"active": [], "selected": ["codex"], "selection_known": true}
        });
        assert_eq!(
            parse_agent_readiness(&state),
            AgentReadiness::ModelSelectionRequired { agent: "codex".into() }
        );

        let unavailable = json!({
            "account": {"status": "authorized"},
            "runtime": {
                "stage": "ready",
                "events": {
                    "route_results": {
                        "results": r#"[{"agent":"pi","status":"model_unavailable"}]"#
                    }
                }
            },
            "services": {"active": [], "selected": [], "selection_known": true}
        });
        assert_eq!(
            parse_agent_readiness(&unavailable),
            AgentReadiness::ModelSelectionRequired { agent: "pi".into() }
        );
    }
}
