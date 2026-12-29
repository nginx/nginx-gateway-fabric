package config

import (
	"testing"

	"github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
)

func strPtr(s string) *string { return &s }

func TestZoneSizeCalculatorResolve(t *testing.T) {
	t.Parallel()

	tests := []struct {
		overrides map[string]int64
		explicit  *string
		name      string
		expected  string
		profile   ZoneSizeProfile
	}{
		{
			name:     "nil (unset) HTTP OSS uses static default",
			profile:  HTTPOSS,
			expected: "512k",
		},
		{
			name:     "nil (unset) HTTP Plus uses static default",
			profile:  HTTPPlus,
			expected: "2m",
		},
		{
			name:     "nil (unset) Stream OSS uses static default",
			profile:  StreamOSS,
			expected: "512k",
		},
		{
			name:     "nil (unset) Stream Plus uses static default",
			profile:  StreamPlus,
			expected: "1m",
		},
		{
			name:     `explicit "auto" HTTP OSS uses 64k cold start`,
			explicit: strPtr("auto"),
			profile:  HTTPOSS,
			expected: "64k",
		},
		{
			name:     `explicit "auto" HTTP Plus uses 64k cold start`,
			explicit: strPtr("auto"),
			profile:  HTTPPlus,
			expected: "64k",
		},
		{
			name:     `explicit "auto" Stream OSS uses 64k cold start`,
			explicit: strPtr("auto"),
			profile:  StreamOSS,
			expected: "64k",
		},
		{
			name:     `explicit "auto" Stream Plus uses 64k cold start`,
			explicit: strPtr("auto"),
			profile:  StreamPlus,
			expected: "64k",
		},
		{
			name:     "explicit static size ignores profile default",
			explicit: strPtr("10m"),
			profile:  HTTPOSS,
			expected: "10m",
		},
		{
			name:      "nil (unset) ignores override and uses static default",
			overrides: map[string]int64{"my-upstream": 4 * 1024 * 1024},
			profile:   HTTPOSS,
			expected:  "512k",
		},
		{
			name:      `explicit "auto" uses override when one exists`,
			overrides: map[string]int64{"my-upstream": 4 * 1024 * 1024},
			explicit:  strPtr("auto"),
			profile:   HTTPOSS,
			expected:  "4m",
		},
		{
			name:      "explicit static size ignores override",
			overrides: map[string]int64{"my-upstream": 4 * 1024 * 1024},
			explicit:  strPtr("10m"),
			profile:   HTTPOSS,
			expected:  "10m",
		},
		{
			name:      "does not apply another upstream's override",
			overrides: map[string]int64{"other-upstream": 4 * 1024 * 1024},
			profile:   HTTPOSS,
			expected:  "512k",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)

			calc := NewZoneSizeCalculator(tc.overrides, shared.DefaultZoneSizeMaxSize)
			result := calc.Resolve("my-upstream", tc.explicit, tc.profile)
			g.Expect(result).To(gomega.Equal(tc.expected))
		})
	}
}

func TestIsAuto(t *testing.T) {
	t.Parallel()

	tests := []struct {
		explicit *string
		name     string
		expected bool
	}{
		{
			name:     "false for nil (unset requires explicit opt-in)",
			explicit: nil,
			expected: false,
		},
		{
			name:     `true for "auto"`,
			explicit: strPtr("auto"),
			expected: true,
		},
		{
			name:     "false for explicit static size",
			explicit: strPtr("10m"),
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(IsAuto(tc.explicit)).To(gomega.Equal(tc.expected))
		})
	}
}

func TestZoneSizeCalculatorCurrentSizeBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		overrides map[string]int64
		name      string
		expected  int64
	}{
		{
			name:     "returns flat auto-sizing cold start when no override exists",
			expected: 64 * 1024,
		},
		{
			name:      "returns override when one exists",
			overrides: map[string]int64{"my-upstream": 4 * 1024 * 1024},
			expected:  4 * 1024 * 1024,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)

			calc := NewZoneSizeCalculator(tc.overrides, shared.DefaultZoneSizeMaxSize)
			g.Expect(calc.CurrentSizeBytes("my-upstream")).To(gomega.Equal(tc.expected))
		})
	}
}

func TestZoneSizeCalculatorNextSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		maxSize int64
		current int64
		expNext int64
		expOK   bool
	}{
		{
			name:    "doubles the current size",
			maxSize: shared.DefaultZoneSizeMaxSize,
			current: 1024 * 1024,
			expNext: 2 * 1024 * 1024,
			expOK:   true,
		},
		{
			name:    "caps growth at maxSize",
			maxSize: 3 * 1024 * 1024,
			current: 2 * 1024 * 1024,
			expNext: 3 * 1024 * 1024,
			expOK:   true,
		},
		{
			name:    "returns false when already at maxSize",
			maxSize: 2 * 1024 * 1024,
			current: 2 * 1024 * 1024,
			expNext: 2 * 1024 * 1024,
			expOK:   false,
		},
		{
			name:    "returns false when already above maxSize",
			maxSize: 1024 * 1024,
			current: 2 * 1024 * 1024,
			expNext: 2 * 1024 * 1024,
			expOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)

			calc := NewZoneSizeCalculator(nil, tc.maxSize)
			next, ok := calc.NextSize(tc.current)
			g.Expect(ok).To(gomega.Equal(tc.expOK))
			g.Expect(next).To(gomega.Equal(tc.expNext))
		})
	}
}

func TestZoneSizeCalculatorPrevSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current int64
		expPrev int64
		expOK   bool
	}{
		{
			name:    "halves the current size",
			current: 4 * 1024 * 1024,
			expPrev: 2 * 1024 * 1024,
			expOK:   true,
		},
		{
			name:    "returns false when already at floor",
			current: 64 * 1024,
			expPrev: 64 * 1024,
			expOK:   false,
		},
		{
			name:    "returns false when already below floor",
			current: 32 * 1024,
			expPrev: 32 * 1024,
			expOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)

			calc := NewZoneSizeCalculator(nil, shared.DefaultZoneSizeMaxSize)
			prev, ok := calc.PrevSize(tc.current)
			g.Expect(ok).To(gomega.Equal(tc.expOK))
			g.Expect(prev).To(gomega.Equal(tc.expPrev))
		})
	}
}

func TestZoneSizeProfiles(t *testing.T) {
	t.Parallel()

	g := gomega.NewWithT(t)
	g.Expect(HTTPProfile(false)).To(gomega.Equal(HTTPOSS))
	g.Expect(HTTPProfile(true)).To(gomega.Equal(HTTPPlus))
	g.Expect(StreamProfile(false)).To(gomega.Equal(StreamOSS))
	g.Expect(StreamProfile(true)).To(gomega.Equal(StreamPlus))
}

func TestBytesToString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		expected string
		bytes    int64
	}{
		{"256 bytes", "1k", 256},
		{"rounds up 1025 bytes to 2k", "2k", 1025},
		{"256k bytes", "256k", 256 * 1024},
		{"512k bytes", "512k", 512 * 1024},
		{"1m bytes (exact MiB)", "1m", 1024 * 1024},
		{"2m bytes", "2m", 2 * 1024 * 1024},
		{"5m bytes (exact MiB above 1m)", "5m", 5 * 1024 * 1024},
		{"512m bytes", "512m", 512 * 1024 * 1024},
		{"1m + 512k bytes (non-exact MiB stays k)", "1536k", 1536 * 1024},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(bytesToString(tc.bytes)).To(gomega.Equal(tc.expected))
		})
	}
}
