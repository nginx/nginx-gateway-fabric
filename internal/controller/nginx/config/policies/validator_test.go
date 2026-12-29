package policies_test

import (
	"testing"

	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/policiesfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
)

func newPolicy(name string) *policiesfakes.PolicyMock {
	return &policiesfakes.PolicyMock{
		GetNameFunc: func() string { return name },
	}
}

func newValidator(validateMsg, globalMsg string, conflicts bool) *policiesfakes.FakeValidator {
	return &policiesfakes.FakeValidator{
		ValidateStub: func(_ policies.Policy) []conditions.Condition {
			return []conditions.Condition{conditions.NewPolicyInvalid(validateMsg)}
		},
		ValidateGlobalSettingsStub: func(_ policies.Policy, _ *policies.GlobalSettings) []conditions.Condition {
			return []conditions.Condition{conditions.NewPolicyInvalid(globalMsg)}
		},
		ConflictsStub: func(_, _ policies.Policy) bool { return conflicts },
	}
}

func newTestManager() *policies.CompositeValidator {
	appleGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "apple"}
	orangeGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "orange"}
	bananaGVK := schema.GroupVersionKind{Group: "fruit", Version: "1", Kind: "banana"}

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

	return policies.NewManager(
		mustExtractGVK,
		policies.ManagerConfig{
			Validator: newValidator("Apple error", "Apple global settings error", true),
			GVK:       appleGVK,
		},
		policies.ManagerConfig{
			Validator: newValidator("Orange error", "Orange global settings error", false),
			GVK:       orangeGVK,
		},
		policies.ManagerConfig{
			Validator: &policiesfakes.FakeValidator{},
			GVK:       bananaGVK,
		},
	)
}

func TestPolicyCompositeValidator(t *testing.T) {
	t.Parallel()

	mgr := newTestManager()

	tests := []struct {
		policy       policies.Policy
		name         string
		expValidate  string
		expGlobal    string
		expConflicts bool
	}{
		{
			name:         "apple",
			policy:       newPolicy("apple"),
			expValidate:  "Apple error",
			expGlobal:    "Apple global settings error",
			expConflicts: true,
		},
		{
			name:         "orange",
			policy:       newPolicy("orange"),
			expValidate:  "Orange error",
			expGlobal:    "Orange global settings error",
			expConflicts: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conds := mgr.Validate(test.policy)
			g.Expect(conds).To(HaveLen(1))
			g.Expect(conds[0].Message).To(Equal(test.expValidate))

			conds = mgr.ValidateGlobalSettings(test.policy, &policies.GlobalSettings{})
			g.Expect(conds).To(HaveLen(1))
			g.Expect(conds[0].Message).To(Equal(test.expGlobal))

			g.Expect(mgr.Conflicts(test.policy, test.policy)).To(Equal(test.expConflicts))
		})
	}
}

func TestPolicyCompositeValidatorPanics(t *testing.T) {
	t.Parallel()

	mgr := newTestManager()
	bananaPolicy := newPolicy("banana")

	tests := []struct {
		fn   func()
		name string
	}{
		{
			name: "panics on call to validate when policy is not registered",
			fn: func() {
				_ = mgr.Validate(&policiesfakes.PolicyMock{})
			},
		},
		{
			name: "panics on call to conflicts when policy is not registered",
			fn: func() {
				_ = mgr.Conflicts(&policiesfakes.PolicyMock{}, &policiesfakes.PolicyMock{})
			},
		},
		{
			name: "panics on call to conflicts when no validator is registered for policy",
			fn: func() {
				_ = mgr.Conflicts(bananaPolicy, bananaPolicy)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(test.fn).To(Panic())
		})
	}
}
