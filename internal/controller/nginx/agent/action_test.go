package agent

import (
	"testing"

	pb "github.com/nginx/agent/v3/api/grpc/mpi/v1"
	. "github.com/onsi/gomega"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestChangedUpstreamActions(t *testing.T) {
	t.Parallel()

	httpAction := func(name, server string) *pb.NGINXPlusAction {
		return &pb.NGINXPlusAction{
			Action: &pb.NGINXPlusAction_UpdateHttpUpstreamServers{
				UpdateHttpUpstreamServers: &pb.UpdateHTTPUpstreamServers{
					HttpUpstreamName: name,
					Servers: []*structpb.Struct{
						{Fields: map[string]*structpb.Value{"server": {Kind: &structpb.Value_StringValue{StringValue: server}}}},
					},
				},
			},
		}
	}
	streamAction := func(name, server string) *pb.NGINXPlusAction {
		return &pb.NGINXPlusAction{
			Action: &pb.NGINXPlusAction_UpdateStreamServers{
				UpdateStreamServers: &pb.UpdateStreamServers{
					UpstreamStreamName: name,
					Servers: []*structpb.Struct{
						{Fields: map[string]*structpb.Value{"server": {Kind: &structpb.Value_StringValue{StringValue: server}}}},
					},
				},
			},
		}
	}

	tests := []struct {
		name    string
		prev    []*pb.NGINXPlusAction
		desired []*pb.NGINXPlusAction
		exp     []*pb.NGINXPlusAction
	}{
		{
			name:    "returns all desired actions when there is no prior state",
			prev:    nil,
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), streamAction("s1", "2.0.0.1:90")},
			exp:     []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), streamAction("s1", "2.0.0.1:90")},
		},
		{
			name:    "returns nothing when no upstream has changed",
			prev:    []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), streamAction("s1", "2.0.0.1:90")},
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), streamAction("s1", "2.0.0.1:90")},
			exp:     nil,
		},
		{
			name:    "returns only the HTTP upstream whose server list changed",
			prev:    []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), httpAction("up2", "1.0.0.2:80")},
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.9:80"), httpAction("up2", "1.0.0.2:80")},
			exp:     []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.9:80")},
		},
		{
			name:    "returns only a newly added HTTP upstream",
			prev:    []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80")},
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), httpAction("up2", "1.0.0.2:80")},
			exp:     []*pb.NGINXPlusAction{httpAction("up2", "1.0.0.2:80")},
		},
		{
			name:    "returns only the stream upstream whose server list changed",
			prev:    []*pb.NGINXPlusAction{streamAction("s1", "2.0.0.1:90"), streamAction("s2", "2.0.0.2:90")},
			desired: []*pb.NGINXPlusAction{streamAction("s1", "2.0.0.9:90"), streamAction("s2", "2.0.0.2:90")},
			exp:     []*pb.NGINXPlusAction{streamAction("s1", "2.0.0.9:90")},
		},
		{
			name:    "returns nothing when prev and desired have the same content in a different order",
			prev:    []*pb.NGINXPlusAction{httpAction("up2", "1.0.0.2:80"), httpAction("up1", "1.0.0.1:80")},
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), httpAction("up2", "1.0.0.2:80")},
			exp:     nil,
		},
		{
			name:    "does not return an upstream that was removed from desired",
			prev:    []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80"), httpAction("up2", "1.0.0.2:80")},
			desired: []*pb.NGINXPlusAction{httpAction("up1", "1.0.0.1:80")},
			exp:     nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(changedUpstreamActions(tt.prev, tt.desired)).To(Equal(tt.exp))
		})
	}
}

func TestHttpUpstreamsEqual(t *testing.T) {
	t.Parallel()

	tests := []struct {
		upstreamA *pb.UpdateHTTPUpstreamServers
		upstreamB *pb.UpdateHTTPUpstreamServers
		name      string
		expected  bool
	}{
		{
			name: "HTTP upstreams are equal",
			upstreamA: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			upstreamB: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			expected: true,
		},
		{
			name: "HTTP upstreams have different upstream names",
			upstreamA: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
			},
			upstreamB: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream2",
			},
			expected: false,
		},
		{
			name: "HTTP upstreams have different server lengths",
			upstreamA: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			upstreamB: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
					{Fields: map[string]*structpb.Value{"key2": {Kind: &structpb.Value_StringValue{StringValue: "value2"}}}},
				},
			},
			expected: false,
		},
		{
			name: "HTTP upstreams have different server contents",
			upstreamA: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value1"}}}},
				},
			},
			upstreamB: &pb.UpdateHTTPUpstreamServers{
				HttpUpstreamName: "upstream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value2"}}}},
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(httpUpstreamsEqual(tt.upstreamA, tt.upstreamB)).To(Equal(tt.expected))
		})
	}
}

func TestStreamUpstreamsEqual(t *testing.T) {
	t.Parallel()

	tests := []struct {
		upstreamA *pb.UpdateStreamServers
		upstreamB *pb.UpdateStreamServers
		name      string
		expected  bool
	}{
		{
			name: "Stream upstreams are equal",
			upstreamA: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			upstreamB: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			expected: true,
		},
		{
			name: "Stream have different upstream names",
			upstreamA: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
			},
			upstreamB: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream2",
			},
			expected: false,
		},
		{
			name: "Stream upstreams have different server lengths",
			upstreamA: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
				},
			},
			upstreamB: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}}},
					{Fields: map[string]*structpb.Value{"key2": {Kind: &structpb.Value_StringValue{StringValue: "value2"}}}},
				},
			},
			expected: false,
		},
		{
			name: "Stream upstreams have different server contents",
			upstreamA: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value1"}}}},
				},
			},
			upstreamB: &pb.UpdateStreamServers{
				UpstreamStreamName: "stream1",
				Servers: []*structpb.Struct{
					{Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value2"}}}},
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(streamUpstreamsEqual(tt.upstreamA, tt.upstreamB)).To(Equal(tt.expected))
		})
	}
}

func TestStructsEqual(t *testing.T) {
	t.Parallel()

	tests := []struct {
		structA  *structpb.Struct
		structB  *structpb.Struct
		name     string
		expected bool
	}{
		{
			name: "Structs are equal",
			structA: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}},
			},
			structB: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}},
			},
			expected: true,
		},
		{
			name: "Structs have different values",
			structA: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "value"}}},
			},
			structB: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key": {Kind: &structpb.Value_StringValue{StringValue: "different"}}},
			},
			expected: false,
		},
		{
			name: "Structs have different keys",
			structA: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key1": {Kind: &structpb.Value_StringValue{StringValue: "value"}}},
			},
			structB: &structpb.Struct{
				Fields: map[string]*structpb.Value{"key2": {Kind: &structpb.Value_StringValue{StringValue: "value"}}},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(structsEqual(tt.structA, tt.structB)).To(Equal(tt.expected))
		})
	}
}

func TestValuesEqual(t *testing.T) {
	t.Parallel()

	tests := []struct {
		valueA   *structpb.Value
		valueB   *structpb.Value
		name     string
		expected bool
	}{
		{
			name:     "StringValues are equal",
			valueA:   &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "value"}},
			valueB:   &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "value"}},
			expected: true,
		},
		{
			name:     "NumberValues are equal",
			valueA:   &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 1}},
			valueB:   &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 1}},
			expected: true,
		},
		{
			name:     "StringValues are not equal",
			valueA:   &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "value"}},
			valueB:   &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "different"}},
			expected: false,
		},
		{
			name:     "NumberValues are not equal",
			valueA:   &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 1}},
			valueB:   &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 2}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(valuesEqual(tt.valueA, tt.valueB)).To(Equal(tt.expected))
		})
	}
}
