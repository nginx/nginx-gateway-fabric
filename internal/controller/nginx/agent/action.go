package agent

import (
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// upstreamKey identifies the upstream an action updates. It returns an empty string for unknown action types.
func upstreamKey(action *pb.NGINXPlusAction) string {
	switch a := action.Action.(type) {
	case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
		return "http/" + a.UpdateHttpUpstreamServers.GetHttpUpstreamName()
	case *pb.NGINXPlusAction_UpdateStreamServers:
		return "stream/" + a.UpdateStreamServers.GetUpstreamStreamName()
	default:
		return ""
	}
}

// changedActions returns the actions in next that are new, differ from the same-named action in prev,
// or are listed in retry (see upstreamKey).
// Upstreams that only exist in prev are not returned, since there is nothing to update for them.
func changedActions(prev, next []*pb.NGINXPlusAction, retry map[string]struct{}) []*pb.NGINXPlusAction {
	prevHTTP, prevStream := indexActionsByName(prev)
	changed := make([]*pb.NGINXPlusAction, 0, len(next))

	for _, action := range next {
		if _, ok := retry[upstreamKey(action)]; ok {
			changed = append(changed, action)
			continue
		}

		switch a := action.Action.(type) {
		case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
			p, ok := prevHTTP[a.UpdateHttpUpstreamServers.GetHttpUpstreamName()]
			if !ok || !httpUpstreamsEqual(p, a.UpdateHttpUpstreamServers) {
				changed = append(changed, action)
			}
		case *pb.NGINXPlusAction_UpdateStreamServers:
			p, ok := prevStream[a.UpdateStreamServers.GetUpstreamStreamName()]
			if !ok || !streamUpstreamsEqual(p, a.UpdateStreamServers) {
				changed = append(changed, action)
			}
		default:
			changed = append(changed, action)
		}
	}

	return changed
}

// indexActionsByName splits a list of NGINXPlusActions into two maps, keyed by upstream name:
// one for HTTP upstream actions and one for stream upstream actions.
func indexActionsByName(
	actions []*pb.NGINXPlusAction,
) (map[string]*pb.UpdateHTTPUpstreamServers, map[string]*pb.UpdateStreamServers) {
	httpActions := make(map[string]*pb.UpdateHTTPUpstreamServers, len(actions))
	streamActions := make(map[string]*pb.UpdateStreamServers, len(actions))

	for _, action := range actions {
		switch a := action.Action.(type) {
		case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
			httpActions[a.UpdateHttpUpstreamServers.GetHttpUpstreamName()] = a.UpdateHttpUpstreamServers
		case *pb.NGINXPlusAction_UpdateStreamServers:
			streamActions[a.UpdateStreamServers.GetUpstreamStreamName()] = a.UpdateStreamServers
		}
	}

	return httpActions, streamActions
}

func httpUpstreamsEqual(a, b *pb.UpdateHTTPUpstreamServers) bool {
	if a.HttpUpstreamName != b.HttpUpstreamName {
		return false
	}

	if len(a.Servers) != len(b.Servers) {
		return false
	}

	for i := range a.Servers {
		if !structsEqual(a.Servers[i], b.Servers[i]) {
			return false
		}
	}

	return true
}

func streamUpstreamsEqual(a, b *pb.UpdateStreamServers) bool {
	if a.UpstreamStreamName != b.UpstreamStreamName {
		return false
	}

	if len(a.Servers) != len(b.Servers) {
		return false
	}

	for i := range a.Servers {
		if !structsEqual(a.Servers[i], b.Servers[i]) {
			return false
		}
	}

	return true
}

func structsEqual(a, b *structpb.Struct) bool {
	if len(a.Fields) != len(b.Fields) {
		return false
	}

	for key, valueA := range a.Fields {
		valueB, exists := b.Fields[key]
		if !exists || !valuesEqual(valueA, valueB) {
			return false
		}
	}

	return true
}

func valuesEqual(a, b *structpb.Value) bool {
	switch valueA := a.Kind.(type) {
	case *structpb.Value_StringValue:
		valueB, ok := b.Kind.(*structpb.Value_StringValue)
		return ok && valueA.StringValue == valueB.StringValue
	case *structpb.Value_NumberValue:
		valueB, ok := b.Kind.(*structpb.Value_NumberValue)
		return ok && valueA.NumberValue == valueB.NumberValue
	default:
		return false
	}
}
