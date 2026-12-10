//! Status -> verdict, as in `ngx_http_auth_request_module`: 2xx allows, 401/403 pass through,
//! anything else (including 0 = unreachable) is 500.

/// Access decision for the main request.
#[derive(Debug, PartialEq, Eq)]
pub enum Verdict {
    Allow,
    Deny(u16),
}

pub fn verdict_for_status(status: u16) -> Verdict {
    match status {
        200..=299 => Verdict::Allow,
        401 | 403 => Verdict::Deny(status),
        _ => Verdict::Deny(500),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn verdict_for_status_maps_like_auth_request() {
        use Verdict::*;
        for (status, want) in [
            (200, Allow),
            (204, Allow),
            (299, Allow),
            (401, Deny(401)),
            (403, Deny(403)),
            (0, Deny(500)),
            (199, Deny(500)),
            (300, Deny(500)),
            (302, Deny(500)),
            (400, Deny(500)),
            (404, Deny(500)),
            (500, Deny(500)),
            (502, Deny(500)),
        ] {
            assert_eq!(verdict_for_status(status), want, "status {status}");
        }
    }
}
