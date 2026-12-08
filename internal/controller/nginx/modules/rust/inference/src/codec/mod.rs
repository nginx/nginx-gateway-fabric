//! Codec modules for the Endpoint Picker Protocol.
//!
//! Encoding/decoding of ext_proc gRPC messages, endpoint parsing,
//! header mutations, and notify-tier response building.

pub(crate) mod endpoint;
pub(crate) mod grpc;
pub(crate) mod mutations;
pub(crate) mod notify;
pub(crate) mod request;
pub(crate) mod response;

/// Dynamic-metadata namespace carrying the selected and served endpoints.
pub(crate) const ENVOY_LB_NS: &str = "envoy.lb";

#[cfg(test)]
pub(crate) mod test_util {
    use envoy_types::pb::envoy::config::core::v3::{
        HeaderValue, HeaderValueOption, header_value_option::HeaderAppendAction,
    };
    use envoy_types::pb::envoy::service::ext_proc::v3::{HeaderMutation, ProcessingRequest};
    use envoy_types::pb::envoy::r#type::v3::HttpStatus;
    use envoy_types::pb::envoy::service::ext_proc::v3::ImmediateResponse;
    use prost::Message;

    use super::grpc;

    /// Decode a single framed `ProcessingRequest`, asserting the frame is
    /// exactly the canonical encoding of the decoded message.
    pub(crate) fn decode_request(frame: &[u8]) -> ProcessingRequest {
        let (payload, rest) = grpc::decode(frame).unwrap();
        assert!(rest.is_empty());
        let req = ProcessingRequest::decode(payload).unwrap();
        assert_eq!(frame, grpc::encode(&req.encode_to_vec()));
        req
    }

    /// Build a HeaderValue with key and raw_value.
    pub(crate) fn header_value(key: impl Into<String>, raw: impl Into<Vec<u8>>) -> HeaderValue {
        let mut hv = HeaderValue::default();
        hv.key = key.into();
        hv.raw_value = raw.into();
        hv
    }

    /// Build a HeaderValueOption with a header and OverwriteIfExistsOrAdd action.
    pub(crate) fn header_value_option(
        key: impl Into<String>,
        raw: impl Into<Vec<u8>>,
    ) -> HeaderValueOption {
        let mut hvo = HeaderValueOption::default();
        hvo.header = Some(header_value(key, raw));
        hvo.append_action = HeaderAppendAction::OverwriteIfExistsOrAdd as i32;
        hvo
    }

    /// Build a HeaderMutation from sets and removes.
    pub(crate) fn header_mutation(
        sets: Vec<HeaderValueOption>,
        removes: Vec<String>,
    ) -> HeaderMutation {
        let mut hm = HeaderMutation::default();
        hm.set_headers = sets;
        hm.remove_headers = removes;
        hm
    }

    /// Build an ImmediateResponse with the given status code.
    pub(crate) fn immediate_response(code: i32) -> ImmediateResponse {
        let mut hs = HttpStatus::default();
        hs.code = code;
        let mut ir = ImmediateResponse::default();
        ir.status = Some(hs);
        ir
    }
}
