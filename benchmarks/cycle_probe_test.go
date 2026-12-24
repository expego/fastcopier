package benchmarks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	mapstructure "github.com/go-viper/mapstructure/v2"
	goclone "github.com/huandu/go-clone"
	"github.com/jinzhu/copier"
	deepcopy "github.com/tiendc/go-deepcopy"
	"github.com/ulule/deepcopier"
)

const (
	probeLibEnv   = "CYCLE_PROBE_LIB"
	probeOutEnv   = "CYCLE_PROBE_OUT"
	probeMarker   = "cycle-probe:"
	probeTimeout  = 20 * time.Second
	probeMaxStack = 64 << 20 // runaway recursion dies early instead of growing to 1 GB
)

type probeResult struct {
	Outcome string   `json:"outcome"` // ok, error, stack overflow, timeout or crash
	Shared  []string `json:"shared,omitempty"`
}

// probeCopies is keyed by the lib names used in the benchmark function names.
var probeCopies = map[string]func(src *Organisation) (Organisation, error){
	"GoDeepCopy": func(src *Organisation) (dst Organisation, err error) {
		return dst, deepcopy.Copy(&dst, src)
	},
	"JinzhuCopier": func(src *Organisation) (dst Organisation, err error) {
		return dst, copier.Copy(&dst, src)
	},
	"JinzhuDeepCopy": func(src *Organisation) (dst Organisation, err error) {
		return dst, copier.CopyWithOption(&dst, src, copier.Option{DeepCopy: true})
	},
	"Deepcopier": func(src *Organisation) (dst Organisation, err error) {
		return dst, deepcopier.Copy(src).To(&dst)
	},
	"Mapstructure": func(src *Organisation) (dst Organisation, err error) {
		return dst, mapstructure.Decode(*src, &dst)
	},
	"HuanduGoClone": func(src *Organisation) (Organisation, error) {
		return goclone.Clone(*src).(Organisation), nil
	},
	"JSONRoundTrip": func(src *Organisation) (dst Organisation, err error) {
		data, err := json.Marshal(src)
		if err != nil {
			return dst, err
		}
		return dst, json.Unmarshal(data, &dst)
	},
}

// A stack overflow is fatal and unrecoverable, so each library runs in a child process.
func TestCycleProbe(t *testing.T) {
	if lib := os.Getenv(probeLibEnv); lib != "" {
		runProbe(t, lib)
		return
	}
	results := map[string]probeResult{}
	for lib := range probeCopies {
		results[lib] = probeChild(t, lib)
		t.Logf("%s: %s, shared %v", lib, results[lib].Outcome, results[lib].Shared)
	}
	out := os.Getenv(probeOutEnv)
	if out == "" {
		return
	}
	data, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatalf("encoding probe results: %v", err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatalf("writing probe results: %v", err)
	}
}

func runProbe(t *testing.T, lib string) {
	run, ok := probeCopies[lib]
	if !ok {
		t.Fatalf("unknown library %q", lib)
	}
	debug.SetMaxStack(probeMaxStack)
	src := makeOrganisation()
	dst, err := run(&src)
	res := probeResult{Outcome: "ok"}
	if err != nil {
		res.Outcome = "error"
		t.Log(err)
	} else {
		res.Shared = sharedRefs(&src, &dst)
	}
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encoding probe result: %v", err)
	}
	fmt.Printf("%s%s\n", probeMarker, data)
}

func probeChild(t *testing.T, lib string) probeResult {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCycleProbe$")
	cmd.Env = append(os.Environ(), probeLibEnv+"="+lib)
	out, err := cmd.CombinedOutput()
	switch {
	case ctx.Err() != nil:
		return probeResult{Outcome: "timeout"}
	case err != nil && strings.Contains(string(out), "goroutine stack exceeds"):
		return probeResult{Outcome: "stack overflow"}
	case err != nil:
		t.Logf("%s crashed: %v\n%.2000s", lib, err, out)
		return probeResult{Outcome: "crash"}
	}
	_, line, found := strings.Cut(string(out), probeMarker)
	line, _, _ = strings.Cut(line, "\n")
	var res probeResult
	if err := json.Unmarshal([]byte(line), &res); !found || err != nil {
		t.Fatalf("%s: unreadable probe output: %v\n%s", lib, err, out)
	}
	return res
}
