//! Location configuration for the ext-auth-body module.

/// Location configuration.
#[derive(Default)]
pub struct LocConf {
    /// Auth subrequest URI (`ext_auth_body_request`); `None` disables the module.
    pub auth_uri: Option<String>,
}

impl LocConf {
    /// Inherit unset settings from the parent, including into the conf a location-level `if` creates.
    pub fn merge_from(&mut self, prev: &Self) {
        if self.auth_uri.is_none() {
            self.auth_uri.clone_from(&prev.auth_uri);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn conf(uri: Option<&str>) -> LocConf {
        LocConf {
            auth_uri: uri.map(str::to_string),
        }
    }

    #[test]
    fn merge_from() {
        for (child, parent, want) in [
            (None, Some("/_auth"), Some("/_auth")),
            (Some("/_child"), Some("/_parent"), Some("/_child")),
            (None, None, None),
        ] {
            let mut c = conf(child);
            c.merge_from(&conf(parent));
            assert_eq!(
                c.auth_uri.as_deref(),
                want,
                "child {child:?} parent {parent:?}"
            );
        }
    }
}
