package config

import (
	"testing"

	"github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
)

func strPtr(s string) *string { return &s }

func TestZoneSize(t *testing.T) {
	t.Parallel()

	newCalculator := func() *ZoneSizeCalculator {
		return NewZoneSizeCalculator(nil, shared.DefaultZoneSizeMaxSize)
	}

	t.Run("Resolve", func(t *testing.T) {
		t.Parallel()
		t.Run("per-profile static defaults for nil (unset) explicit, when no override exists", func(t *testing.T) {
			t.Parallel()
			cases := []struct {
				explicit *string
				name     string
				expected string
				profile  ZoneSizeProfile
			}{
				{nil, "nil (unset) HTTP OSS", "512k", HTTPOSS},
				{nil, "nil (unset) HTTP Plus", "2m", HTTPPlus},
				{nil, "nil (unset) Stream OSS", "512k", StreamOSS},
				{nil, "nil (unset) Stream Plus", "1m", StreamPlus},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					g := gomega.NewWithT(t)
					calc := newCalculator()
					result := calc.Resolve("my-upstream", tc.explicit, tc.profile)
					g.Expect(result).To(gomega.Equal(tc.expected))
				})
			}
		})

		t.Run("explicit auto uses a 64k cold start for every profile without an override", func(t *testing.T) {
			t.Parallel()
			cases := []struct {
				explicit *string
				name     string
				expected string
				profile  ZoneSizeProfile
			}{
				{strPtr("auto"), `"auto" HTTP OSS`, "64k", HTTPOSS},
				{strPtr("auto"), `"auto" HTTP Plus`, "64k", HTTPPlus},
				{strPtr("auto"), `"auto" Stream OSS`, "64k", StreamOSS},
				{strPtr("auto"), `"auto" Stream Plus`, "64k", StreamPlus},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					g := gomega.NewWithT(t)
					calc := newCalculator()
					result := calc.Resolve("my-upstream", tc.explicit, tc.profile)
					g.Expect(result).To(gomega.Equal(tc.expected))
				})
			}
		})

		t.Run("resolves nil and \"auto\" to different sizes when no override exists (nil stays at the "+
			"static per-profile default; auto cold-starts at a flat 64k)", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			g.Expect(calc.Resolve("my-upstream", nil, HTTPPlus)).To(gomega.Equal("2m"))
			g.Expect(calc.Resolve("my-upstream", strPtr("auto"), HTTPPlus)).To(gomega.Equal("64k"))
		})

		t.Run("returns an explicit static size verbatim, ignoring the profile default", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			result := calc.Resolve("my-upstream", strPtr("10m"), HTTPOSS)
			g.Expect(result).To(gomega.Equal("10m"))
		})

		t.Run("ignores any override for a nil (unset) explicit, always using the static default", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			overrides := map[string]int64{"my-upstream": 4 * 1024 * 1024}
			calc := NewZoneSizeCalculator(overrides, shared.DefaultZoneSizeMaxSize)

			result := calc.Resolve("my-upstream", nil, HTTPOSS)
			g.Expect(result).To(gomega.Equal("512k"))
		})

		t.Run("uses the override for an upstream when one exists, for explicit auto", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			overrides := map[string]int64{"my-upstream": 4 * 1024 * 1024}
			calc := NewZoneSizeCalculator(overrides, shared.DefaultZoneSizeMaxSize)

			result := calc.Resolve("my-upstream", strPtr("auto"), HTTPOSS)
			g.Expect(result).To(gomega.Equal("4m"))
		})

		t.Run("does not apply an override to an upstream with an explicit static size", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			overrides := map[string]int64{"my-upstream": 4 * 1024 * 1024}
			calc := NewZoneSizeCalculator(overrides, shared.DefaultZoneSizeMaxSize)

			result := calc.Resolve("my-upstream", strPtr("10m"), HTTPOSS)
			g.Expect(result).To(gomega.Equal("10m"))
		})

		t.Run("does not apply another upstream's override", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			overrides := map[string]int64{"other-upstream": 4 * 1024 * 1024}
			calc := NewZoneSizeCalculator(overrides, shared.DefaultZoneSizeMaxSize)

			result := calc.Resolve("my-upstream", nil, HTTPOSS)
			g.Expect(result).To(gomega.Equal("512k"))
		})
	})

	t.Run("IsAuto", func(t *testing.T) {
		t.Parallel()
		t.Run("is false for nil (unset requires an explicit opt-in to auto-sizing)", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(IsAuto(nil)).To(gomega.BeFalse())
		})

		t.Run(`is true for "auto"`, func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(IsAuto(strPtr("auto"))).To(gomega.BeTrue())
		})

		t.Run("is false for an explicit static size", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(IsAuto(strPtr("10m"))).To(gomega.BeFalse())
		})
	})

	t.Run("CurrentSizeBytes", func(t *testing.T) {
		t.Parallel()
		t.Run("returns the flat auto-sizing cold start when no override exists", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			g.Expect(calc.CurrentSizeBytes("my-upstream")).To(gomega.Equal(int64(64 * 1024)))
		})

		t.Run("returns the override when one exists", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			overrides := map[string]int64{"my-upstream": 4 * 1024 * 1024}
			calc := NewZoneSizeCalculator(overrides, shared.DefaultZoneSizeMaxSize)

			g.Expect(calc.CurrentSizeBytes("my-upstream")).To(gomega.Equal(int64(4 * 1024 * 1024)))
		})
	})

	t.Run("NextSize", func(t *testing.T) {
		t.Parallel()
		t.Run("doubles the current size", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			next, ok := calc.NextSize(1024 * 1024)
			g.Expect(ok).To(gomega.BeTrue())
			g.Expect(next).To(gomega.Equal(int64(2 * 1024 * 1024)))
		})

		t.Run("caps growth at maxSize", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := NewZoneSizeCalculator(nil, 3*1024*1024)

			next, ok := calc.NextSize(2 * 1024 * 1024)
			g.Expect(ok).To(gomega.BeTrue())
			g.Expect(next).To(gomega.Equal(int64(3 * 1024 * 1024)))
		})

		t.Run("returns false when already at maxSize", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := NewZoneSizeCalculator(nil, 2*1024*1024)

			next, ok := calc.NextSize(2 * 1024 * 1024)
			g.Expect(ok).To(gomega.BeFalse())
			g.Expect(next).To(gomega.Equal(int64(2 * 1024 * 1024)))
		})

		t.Run("returns false when already above maxSize", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := NewZoneSizeCalculator(nil, 1024*1024)

			next, ok := calc.NextSize(2 * 1024 * 1024)
			g.Expect(ok).To(gomega.BeFalse())
			g.Expect(next).To(gomega.Equal(int64(2 * 1024 * 1024)))
		})
	})

	t.Run("PrevSize", func(t *testing.T) {
		t.Parallel()
		t.Run("halves the current size", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			prev, ok := calc.PrevSize(4 * 1024 * 1024)
			g.Expect(ok).To(gomega.BeTrue())
			g.Expect(prev).To(gomega.Equal(int64(2 * 1024 * 1024)))
		})

		t.Run("returns false when already at floor", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			prev, ok := calc.PrevSize(64 * 1024)
			g.Expect(ok).To(gomega.BeFalse())
			g.Expect(prev).To(gomega.Equal(int64(64 * 1024)))
		})

		t.Run("returns false when already below floor", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			calc := newCalculator()
			prev, ok := calc.PrevSize(32 * 1024)
			g.Expect(ok).To(gomega.BeFalse())
			g.Expect(prev).To(gomega.Equal(int64(32 * 1024)))
		})
	})

	t.Run("HTTPProfile / StreamProfile", func(t *testing.T) {
		t.Parallel()
		t.Run("selects the correct profile for OSS and Plus", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			g.Expect(HTTPProfile(false)).To(gomega.Equal(HTTPOSS))
			g.Expect(HTTPProfile(true)).To(gomega.Equal(HTTPPlus))
			g.Expect(StreamProfile(false)).To(gomega.Equal(StreamOSS))
			g.Expect(StreamProfile(true)).To(gomega.Equal(StreamPlus))
		})
	})

	t.Run("bytesToString", func(t *testing.T) {
		t.Parallel()
		t.Run("byte conversions", func(t *testing.T) {
			t.Parallel()
			cases := []struct {
				name     string
				expected string
				bytes    int64
			}{
				{"256 bytes", "1k", int64(256)},
				{"256k bytes", "256k", int64(256 * 1024)},
				{"512k bytes", "512k", int64(512 * 1024)},
				{"1m bytes", "1m", int64(1024 * 1024)},
				{"2m bytes", "2m", int64(2 * 1024 * 1024)},
				{"512m bytes", "512m", int64(512 * 1024 * 1024)},
				{"1m + 512k bytes", "1536k", int64(1.5 * 1024 * 1024)},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					g := gomega.NewWithT(t)
					result := bytesToString(tc.bytes)
					g.Expect(result).To(gomega.Equal(tc.expected))
				})
			}
		})

		t.Run("rounds up to nearest k", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			// 1025 bytes should round up to 2k
			result := bytesToString(1025)
			g.Expect(result).To(gomega.Equal("2k"))
		})

		t.Run("uses m only for exact MiB multiples", func(t *testing.T) {
			t.Parallel()
			g := gomega.NewWithT(t)
			// 1,048,576 bytes = 1024k = 1m
			result := bytesToString(1024 * 1024)
			g.Expect(result).To(gomega.Equal("1m"))

			// Ensure it switches to m for values well above 1m
			result = bytesToString(5 * 1024 * 1024)
			g.Expect(result).To(gomega.Equal("5m"))

			// A non-exact-MiB value just above 1024k (e.g. a 1536k max size) must NOT be
			// rounded up to "2m", which would render a size 512k larger than configured.
			result = bytesToString(1536 * 1024)
			g.Expect(result).To(gomega.Equal("1536k"))
		})
	})
}
