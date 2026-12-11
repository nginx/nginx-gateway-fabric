package policies_test

import (
	"testing"

	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	policies "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	policiesfakes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/policiesfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
)

func TestPolicyCompositeValidator(t *testing.T) {
	t.Parallel()

	orangeGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "orange"}
	orangePolicy := &policiesfakes.PolicyMock{
		GetNameFunc: func() string {
			return "orange"
		},
	}

	appleGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "apple"}
	applePolicy := &policiesfakes.PolicyMock{
		GetNameFunc: func() string {
			return "apple"
		},
	}

	bananaGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "banana"}
	bananaPolicy := &policiesfakes.PolicyMock{
		GetNameFunc: func() string {
			return "banana"
		},
	}

	mustExtractGVK := func(object client.Object) schema.GroupVersionKind {
		switch object.GetName() {
		case "apple":
			return appleGVK
		case "orange":
			return orangeGVK
		default:
			return schema.GroupVersionKind{}
		}
	}

	mgr := policies.NewManager(
		mustExtractGVK,
		policies.ManagerConfig{
			Validator: &policiesfakes.FakeValidator{
				ValidateStub: func(_ policies.Policy) []conditions.Condition {
					return []conditions.Condition{conditions.NewPolicyInvalid("Apple error")}
				},
				ValidateGlobalSettingsStub: func(_ policies.Policy, _ *policies.GlobalSettings) []conditions.Condition {
					return []conditions.Condition{conditions.NewPolicyInvalid("Apple global settings error")}
				},
				ConflictsStub: func(_ policies.Policy, _ policies.Policy) bool { return true },
			},
			GVK: appleGVK,
		},
		policies.ManagerConfig{
			Validator: &policiesfakes.FakeValidator{
				ValidateStub: func(_ policies.Policy) []conditions.Condition {
					return []conditions.Condition{conditions.NewPolicyInvalid("Orange error")}
				},
				ValidateGlobalSettingsStub: func(_ policies.Policy, _ *policies.GlobalSettings) []conditions.Condition {
					return []conditions.Condition{conditions.NewPolicyInvalid("Orange global settings error")}
				},
				ConflictsStub: func(_ policies.Policy, _ policies.Policy) bool { return false },
			},
			GVK: orangeGVK,
		},
		policies.ManagerConfig{
			Validator: &policiesfakes.FakeValidator{},
			GVK:       bananaGVK,
		},
	)

	t.Run("Validation", func(t *testing.T) {
		t.Parallel()
		t.Run("Policy is registered with manager", func(t *testing.T) {
			t.Parallel()
			t.Run("Validates the policy", func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				globalSettings := &policies.GlobalSettings{}

				conds := mgr.Validate(applePolicy)
				g.Expect(conds).To(HaveLen(1))
				g.Expect(conds[0].Message).To(Equal("Apple error"))

				conds = mgr.ValidateGlobalSettings(applePolicy, globalSettings)
				g.Expect(conds).To(HaveLen(1))
				g.Expect(conds[0].Message).To(Equal("Apple global settings error"))
				conds = mgr.Validate(orangePolicy)
				g.Expect(conds).To(HaveLen(1))
				g.Expect(conds[0].Message).To(Equal("Orange error"))

				conds = mgr.ValidateGlobalSettings(orangePolicy, globalSettings)
				g.Expect(conds).To(HaveLen(1))
				g.Expect(conds[0].Message).To(Equal("Orange global settings error"))
			})
			t.Run("Returns whether the policies conflict", func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				g.Expect(mgr.Conflicts(applePolicy, applePolicy)).To(BeTrue())
				g.Expect(mgr.Conflicts(orangePolicy, orangePolicy)).To(BeFalse())
			})
		})
		t.Run("Policy is not registered with manager", func(t *testing.T) {
			t.Parallel()
			t.Run("Panics on call to validate", func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				validate := func() {
					_ = mgr.Validate(&policiesfakes.PolicyMock{})
				}

				g.Expect(validate).To(Panic())
			})
			t.Run("panics on call to conflicts", func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				conflict := func() {
					_ = mgr.Conflicts(&policiesfakes.PolicyMock{}, &policiesfakes.PolicyMock{})
				}

				g.Expect(conflict).To(Panic())
			})
			t.Run("panics on call to conflicts when no validator is registered for policy", func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)
				conflict := func() {
					_ = mgr.Conflicts(bananaPolicy, bananaPolicy)
				}

				g.Expect(conflict).To(Panic())
			})
		})
	})
}
