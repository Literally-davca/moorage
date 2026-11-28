package auth

import (
	"reflect"
	"testing"
)

func TestStackOverviewPreferencesNormalization(t *testing.T) {
	// nil stays nil
	p := UserPreferences{Mode: "beginner", OnboardingDone: true}.Normalize()
	if p.StackOverview != nil {
		t.Fatalf("expected nil StackOverview by default, got %+v", p.StackOverview)
	}

	// unknown and duplicate IDs are dropped; omitted hidden gets remaining sections
	p2 := UserPreferences{
		Mode:           "beginner",
		OnboardingDone: true,
		StackOverview: &StackOverviewLayout{
			Left:  []string{"services", "unknown", "services", "setup"},
			Right: []string{"services", "checks", "bad"},
		},
	}.Normalize()
	if p2.StackOverview == nil {
		t.Fatal("expected StackOverview to be preserved across preset normalization")
	}
	if !reflect.DeepEqual(p2.StackOverview.Left, []string{"services", "setup"}) {
		t.Fatalf("left = %v", p2.StackOverview.Left)
	}
	if !reflect.DeepEqual(p2.StackOverview.Right, []string{"checks"}) {
		t.Fatalf("right = %v", p2.StackOverview.Right)
	}
	if !reflect.DeepEqual(p2.StackOverview.Hidden, []string{"attention", "activity", "resources", "data", "deps"}) {
		t.Fatalf("hidden = %v", p2.StackOverview.Hidden)
	}

	// explicit empty hidden puts missing sections in their default columns (forward compat)
	p3 := UserPreferences{
		Mode:           "custom",
		OnboardingDone: true,
		StackOverview: &StackOverviewLayout{
			Left:   []string{"services"},
			Right:  []string{"resources"},
			Hidden: []string{},
		},
	}.Normalize()
	if !reflect.DeepEqual(p3.StackOverview.Left, []string{"services", "attention", "activity"}) {
		t.Fatalf("left with defaults = %v", p3.StackOverview.Left)
	}
	if !reflect.DeepEqual(p3.StackOverview.Right, []string{"resources", "checks", "setup"}) {
		t.Fatalf("right with defaults = %v", p3.StackOverview.Right)
	}
	if !reflect.DeepEqual(p3.StackOverview.Hidden, []string{"data", "deps"}) {
		t.Fatalf("hidden with defaults = %v", p3.StackOverview.Hidden)
	}
}
