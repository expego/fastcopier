package fastcopier

import (
	"sync"
	"testing"
)

type tagSwitchSrc struct {
	A string `fastcopier:"X" copier:"Y"`
	B string `fastcopier:"Y" copier:"X"`
}

type tagSwitchDst struct {
	X string
	Y string
}

func restoreDefaultTag(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		SetDefaultTagName(DefaultTagName)
		ClearCache()
	})
}

func TestSetDefaultTagName_AfterPlanCached(t *testing.T) {
	restoreDefaultTag(t)
	src := tagSwitchSrc{A: "a", B: "b"}

	steps := []struct {
		tag          string
		wantX, wantY string
	}{
		{"fastcopier", "a", "b"},
		{"copier", "b", "a"},
		{"fastcopier", "a", "b"},
	}
	for _, s := range steps {
		SetDefaultTagName(s.tag)
		var dst tagSwitchDst
		if err := Copy(&dst, &src); err != nil {
			t.Fatalf("tag %q: %v", s.tag, err)
		}
		if dst.X != s.wantX || dst.Y != s.wantY {
			t.Errorf("tag %q: got X=%q Y=%q, want X=%q Y=%q", s.tag, dst.X, dst.Y, s.wantX, s.wantY)
		}
	}
}

func TestSetDefaultTagName_ConcurrentWithCopy(t *testing.T) {
	restoreDefaultTag(t)
	src := tagSwitchSrc{A: "a", B: "b"}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				var dst tagSwitchDst
				if err := Copy(&dst, &src); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		SetDefaultTagName("copier")
		SetDefaultTagName("fastcopier")
	}
	wg.Wait()
}
