package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

// Windows tasks: accepted with their runs, disabled ones suspended, next
// runs from an exact schedule and none from a description.
func TestWindowsTasks(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "win-1", OS: "Windows Server 2022 Standard 21H2",
		Timezone: "Europe/Paris", LogSource: "task-scheduler", AgentVersion: "0.4.0"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "nightly", Type: protocol.JobSchTask, Source: `\Backups\Nightly database`, Description: "Nightly database",
			Schedule: "30 2 * * *", Command: `"C:\Program Files\Backup\backup.exe" --all`, User: "SYSTEM"},
		{Key: "weekly", Type: protocol.JobSchTask, Source: `\Reports\Weekly sales`, Description: "Weekly sales",
			Schedule: "0 8,18 * * 1,5", Command: "report.exe", User: `CORP\svc-reports`, Suspended: true},
		{Key: "boot", Type: protocol.JobSchTask, Source: `\Agent at boot`, Description: "Agent at boot",
			Schedule: "At system startup", Command: "agent.exe"},
	}}), 204)

	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=schtask", nil).json(t, &jobs)
	if jobs.Total != 3 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	byKey := map[string]jobDTO{}
	for _, j := range jobs.Items {
		byKey[j.Key] = j
	}
	nightly := byKey["nightly"]
	if nightly.Label != "Nightly database" || nightly.Suspended || nightly.Trackable || !byKey["weekly"].Suspended {
		t.Errorf("jobs = %+v", byKey)
	}
	var detail jobDTO
	e.do("GET", fmt.Sprintf("/api/jobs/%d", nightly.ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) == 0 {
		t.Fatalf("next runs = %v", detail.NextRuns)
	}
	paris, _ := time.LoadLocation("Europe/Paris")
	if l := (*detail.NextRuns)[0].In(paris); l.Hour() != 2 || l.Minute() != 30 {
		t.Errorf("next run %v", l)
	}
	for _, k := range []string{"weekly", "boot"} {
		e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey[k].ID), nil).json(t, &detail)
		if detail.NextRuns != nil && len(*detail.NextRuns) != 0 {
			t.Errorf("%s next runs = %v", k, *detail.NextRuns)
		}
	}

	start := time.Now().UTC().Add(-10 * time.Minute)
	end := start.Add(time.Minute)
	code := 2147942402
	r := e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "schtask-0b6b3c49-8b1d-4b54-9c8a-0f4ad1b3c001", JobKey: "nightly", Source: protocol.SourceTaskScheduler,
			StartedAt: start, EndedAt: &end, ExitCode: &code},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 1 {
		t.Fatalf("events = %+v", er)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", nightly.ID), nil).json(t, &detail)
	if detail.Status != "failing" {
		t.Errorf("status = %s", detail.Status)
	}

	// The upgrade command of a Windows host is the PowerShell one.
	version.Version = "0.5.0"
	defer func() { version.Version = "dev" }()
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if !hosts[0].AgentOutdated || hosts[0].UpgradeCommand != "& ([scriptblock]::Create((irm '"+e.srv.URL+"/install-windows.ps1')))" {
		t.Errorf("upgrade command = %q", hosts[0].UpgradeCommand)
	}
}

func TestWindowsInstaller(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.server.InstallScriptWindows = []byte("$Version = '__CRONCROW_VERSION__'\n$DownloadUrl = '__CRONCROW_DOWNLOAD_URL__'\n")
	r := e.do("GET", "/install-windows.ps1", nil)
	expect(t, r, 200)
	if body := string(r.body); !strings.Contains(body, "$Version = 'latest'") || !strings.Contains(body, "'https://github.com/achedon12/croncrow/releases'") {
		t.Fatalf("install-windows.ps1 = %s", body)
	}

	var tok struct {
		Token          string `json:"token"`
		InstallWindows string `json:"install_command_windows"`
	}
	e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "win"}).json(t, &tok)
	if !strings.HasPrefix(tok.InstallWindows, "$env:CRONCROW_TOKEN='"+tok.Token+"'; ") || strings.Contains(tok.InstallWindows, "-Token") ||
		!strings.HasSuffix(tok.InstallWindows, " -Insecure; Remove-Item Env:CRONCROW_TOKEN") {
		t.Errorf("windows install command = %q", tok.InstallWindows)
	}
}

func TestWindowsInstallCommandQuotesEverything(t *testing.T) {
	got := WindowsInstallCommand("https://cron.example.com/a'b;rm", "ccen_x'y")
	want := "$env:CRONCROW_TOKEN='ccen_x''y'; & ([scriptblock]::Create((irm 'https://cron.example.com/a''b;rm/install-windows.ps1'))) " +
		"-Server 'https://cron.example.com/a''b;rm'; Remove-Item Env:CRONCROW_TOKEN"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
