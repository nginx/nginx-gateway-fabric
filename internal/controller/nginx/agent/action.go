package agent

import (
	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// changedUpstreamActions returns the actions in desired whose server list differs from prev.
func changedUpstreamActions(prev, desired []*pb.NGINXPlusAction) []*pb.NGINXPlusAction {
	prevHTTP, prevStream := indexActionsByName(prev)

	var changed []*pb.NGINXPlusAction
	for _, action := range desired {
		switch a := action.Action.(type) {
		case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
			name := a.UpdateHttpUpstreamServers.GetHttpUpstreamName()
			if p, ok := prevHTTP[name]; !ok || !httpUpstreamsEqual(p, a.UpdateHttpUpstreamServers) {
				changed = append(changed, action)
			}
		case *pb.NGINXPlusAction_UpdateStreamServers:
			name := a.UpdateStreamServers.GetUpstreamStreamName()
			if p, ok := prevStream[name]; !ok || !streamUpstreamsEqual(p, a.UpdateStreamServers) {
				changed = append(changed, action)
			}
		}
	}
	return changed
}

// upstreamNameFromAction returns the upstream name embedded in an NGINXPlusAction.
func upstreamNameFromAction(action *pb.NGINXPlusAction) string {
	switch a := action.Action.(type) {
	case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
		return a.UpdateHttpUpstreamServers.GetHttpUpstreamName()
	case *pb.NGINXPlusAction_UpdateStreamServers:
		return a.UpdateStreamServers.GetUpstreamStreamName()
	default:
		return ""
	}
}

// upstreamKeyFromAction returns a type-qualified key for an NGINXPlusAction,
// distinguishing HTTP and stream upstreams that may share the same name.
func upstreamKeyFromAction(action *pb.NGINXPlusAction) string {
	switch a := action.Action.(type) {
	case *pb.NGINXPlusAction_UpdateHttpUpstreamServers:
		return "http:" + a.UpdateHttpUpstreamServers.GetHttpUpstreamName()
	case *pb.NGINXPlusAction_UpdateStreamServers:
		return "stream:" + a.UpdateStreamServers.GetUpstreamStreamName()
	default:
		return ""
	}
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

	// Index-based comparison is correct only because buildUpstreamServers sorts
	// servers by their "server" field value. If that sort ever changes, this
	// loop must be updated to compare by key rather than by position.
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
		return proto.Equal(a, b)
	}
}
