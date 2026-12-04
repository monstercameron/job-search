package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const skillsHeader = "Alex Example\nalex@example.test\n\nTECHNICAL SKILLS\n"

func TestSkillRowsRoundTripWithSymbolsAndCategoryBoundaries(t *testing.T) {
	raw := skillsHeader + "ETL, SRE, SSO\n- Languages: C++, C#, F#\nFrameworks:\n.NET\nASP.NET Core\nDelivery: CI/CD | Data: SQL Server\nTools: message queues (NATS, RabbitMQ); Node.js\n\nPUBLICATIONS\nA short technical paper."
	plain := resumePlainText(raw)
	want := []string{"ETL, SRE, SSO", "Languages: C++, C#, F#", "Frameworks: .NET, ASP.NET Core", "Delivery: CI/CD", "Data: SQL Server", "Tools: message queues (NATS, RabbitMQ); Node.js"}
	var got []string
	for _, l := range parseResume(plain) {
		if l.Kind == "skillGroup" {
			got = append(got, l.Text)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || resumePlainText(plain) != plain {
		t.Fatal(plain, got)
	}
	files, err := buildResumeFiles("Alex Example", raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"pdf", "docx"} {
		read, err := verifyResumeFile(raw, kind, files["."+kind], true)
		if err != nil {
			t.Fatal(kind, err)
		}
		for _, row := range want {
			if !strings.Contains(read, row) {
				t.Fatal(kind, row, read)
			}
		}
	}
	if verifyResumeFieldBlocks(raw, strings.Replace(plain, "C#, F#\n- Frameworks:", "C#, F# Frameworks:", 1)) == nil {
		t.Fatal("accepted merged skills rows")
	}
	if verifyResumeFieldBlocks(raw, strings.Replace(plain, "- Delivery:", "Delivery:", 1)) == nil {
		t.Fatal("accepted a missing list marker")
	}
	if !strings.Contains(plain, "PUBLICATIONS\nA short technical paper.") {
		t.Fatal("swallowed next section")
	}
}

func TestSavedSkillGroupsRespectProfileChoicesAndScope(t *testing.T) {
	p := ProfilePage{Skills: []ProfileEntry{
		{Title: "Languages", Bullets: "C++, C#, Visual Basic", OnResume: true},
		{Title: "Personal projects", Bullets: "Rust", OnResume: true},
		{Title: "Training", Bullets: "Cloud orchestration (Kubernetes, Nomad)", OnResume: false},
		{Title: "Retired", Bullets: "C, .NET, ColdFusion", OnResume: false},
		{Title: "Libraries", Bullets: "OpenSSL", OnResume: true},
		{Title: "Libraries", Bullets: "LegacyKit", OnResume: false},
	}}
	raw := skillsHeader + "Languages: C++, C#, C; Retired: ImaginarySDK, ColdFusion\nTools: Git, C, Rust, K8s, Nomad\nLibraries: OpenSSL, LegacyKit, OtherHiddenKit, C++\nRuntime: ASP.NET Core, VB.NET, .NET, Objective-C\nProduction: Rust\nPlatforms: Visual Basic, Linux\nTraining:\nUnlistedHiddenTool\nSKILLS\nZig"
	s := buildPipelineSource(p, raw, nil, nil)
	var lines []string
	for _, f := range s.Brief.Facts {
		if f.Group == "skills" {
			lines = append(lines, f.Text)
		}
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{"Tools: Git", "Personal projects: Rust", "Runtime: ASP.NET Core, VB.NET, Objective-C", "Languages: C++, C#", "Libraries: OpenSSL", "Platforms: Visual Basic, Linux", "Zig"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	for _, bad := range []string{"ColdFusion", "ImaginarySDK", "UnlistedHiddenTool", "K8s", "Nomad", "LegacyKit", "OtherHiddenKit", "Production: Rust", "Libraries: OpenSSL, C++", "Tools: Git,", "C#, C;"} {
		if strings.Contains(got, bad) {
			t.Fatal("released excluded or overstated information", bad, got)
		}
	}
	s = buildPipelineSource(ProfilePage{}, skillsHeader+"Tools: C++, Git", nil, nil)
	b, _ := json.Marshal(s.Brief.Facts)
	if !strings.Contains(string(b), "Tools: C++, Git") {
		t.Fatal("lost a skills-only saved base")
	}
}

func TestProfileCanSupportTheSameSkillInDifferentContexts(t *testing.T) {
	rules := newSkillPublication([]ProfileEntry{{Title: "Personal projects", Bullets: "Rust, PostgreSQL", OnResume: true}, {Title: "Systems", Bullets: "Rust", OnResume: true}})
	label := ""
	if got := rules.savedLine("Systems: Rust, Postgres", &label); got != "Systems: Rust" {
		t.Fatal(got)
	}
	overlap := newSkillPublication([]ProfileEntry{{Title: "Languages", Bullets: "Go", OnResume: true}, {Title: "Retired stack", Bullets: "Golang, COBOL", OnResume: false}})
	if got := overlap.savedLine("Programming: Golang, COBOL", &label); got != "Programming: Golang" {
		t.Fatal(got)
	}
	if got := rules.savedLine("Personal projects: Postgres", &label); got != "Personal projects: Postgres" {
		t.Fatal(got)
	}
}

func TestEachGeneratedSkillsRowNeedsAnIndependentCitation(t *testing.T) {
	s, d := pipelineFixture()
	for i := range d.Lines {
		if d.Lines[i].Group == "skills" {
			d.Lines[i].Text = "Languages: Go | Data: SQL"
		}
	}
	_, problems := composeDraft(s, d)
	if !strings.Contains(strings.Join(problems, " "), "one cited line") {
		t.Fatal(problems)
	}
}
