package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type pipelineRecord struct {
	ID      string            `json:"id"`
	JobID   int64             `json:"job_id"`
	Started string            `json:"started"`
	Phase   string            `json:"phase"`
	Error   string            `json:"error,omitempty"`
	Report  pipelineReport    `json:"report"`
	Files   map[string]string `json:"files,omitempty"`
	Hashes  map[string]string `json:"sha256,omitempty"`
}

var pipelineWork = struct {
	sync.Mutex
	active map[string]pipelineRecord
}{active: map[string]pipelineRecord{}}
var pipelineID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{16}$`)

func pipelineDirectory(dir string, job int64) string {
	return filepath.Join(dir, "applications", "reviewed", strconv.FormatInt(job, 10))
}
func startPipeline(dir string, job int64) (pipelineRecord, bool, error) {
	pipelineWork.Lock()
	defer pipelineWork.Unlock()
	key := pipelineDirectory(dir, job)
	if rec, ok := pipelineWork.active[key]; ok {
		return rec, false, nil
	}
	if err := os.MkdirAll(key, 0700); err != nil {
		return pipelineRecord{}, false, err
	}
	token := make([]byte, 8)
	if _, err := rand.Read(token); err != nil {
		return pipelineRecord{}, false, err
	}
	now := time.Now().UTC()
	r := pipelineRecord{ID: now.Format("20060102T150405Z") + "-" + hex.EncodeToString(token), JobID: job, Started: now.Format(time.RFC3339), Phase: "Loading job and résumé evidence", Report: pipelineReport{Status: "running"}}
	pipelineWork.active[key] = r
	return r, true, nil
}

func pipelineHistory(dir string, job int64) ([]pipelineRecord, error) {
	root := pipelineDirectory(dir, job)
	dirents, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var rows []pipelineRecord
	for _, entry := range dirents {
		if !entry.IsDir() || !pipelineID.MatchString(entry.Name()) {
			continue
		}
		rec, err := readPipelineRecord(dir, job, entry.Name())
		if err != nil {
			return nil, err
		}
		rows = append(rows, rec)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return rows, nil
}

func readPipelineRecord(dir string, job int64, id string) (pipelineRecord, error) {
	var r pipelineRecord
	if !pipelineID.MatchString(id) {
		return r, os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(pipelineDirectory(dir, job), id, "review.json"))
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	if r.JobID != job || r.ID != id {
		return r, errors.New("résumé review record does not match this job")
	}
	return r, nil
}

// An approved version must carry two valid decisions about the same rendered PDF.
func validatedApproval(report pipelineReport, pdfHash string) error {
	if report.Status != "approved" || len(report.Rounds) == 0 {
		return errors.New("résumé has no approved review")
	}
	last := report.Rounds[len(report.Rounds)-1]
	if pdfHash == "" || last.PDFSHA != pdfHash {
		return errors.New("reviewed PDF fingerprint does not match")
	}
	for _, verdict := range []*blindVerdict{last.Review, last.HiringReview} {
		if verdict == nil || verdict.Decision != "approve" || verdict.validate() != nil {
			return errors.New("résumé requires approval from both independent reviewers")
		}
	}
	if report.ChecksMissedEvidence && (last.OmissionReview == nil || !last.OmissionReview.cleared()) {
		return errors.New("résumé has an unresolved missed-evidence review")
	}
	if report.ChecksFirstRead && !last.FirstRead.supportedBy(report.SourceMap) {
		return errors.New("résumé requires a first read grounded in its reviewed work examples")
	}
	return report.checkApprovedSources(*last.Review)
}

func storePipelineRecord(dir string, rec *pipelineRecord, output reviewedResume, name string) error {
	root := pipelineDirectory(dir, rec.JobID)
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(root, ".writing-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if rec.Report.Status == "approved" {
		if len(rec.Report.Rounds) == 0 {
			return errors.New("missing file verification")
		}
		check := rec.Report.Rounds[len(rec.Report.Rounds)-1].Exports
		if check == nil || len(output.DOCX) != check.DOCXBytes || fmt.Sprintf("%x", sha256.Sum256(output.DOCX)) != check.DOCXSHA {
			return errors.New("Word file differs from the verified export")
		}
		plain := []byte(output.Text + "\n")
		if fmt.Sprintf("%x", sha256.Sum256(plain)) != check.TextSHA {
			return errors.New("plain text differs from the verified export")
		}
		base := resumeFilename(name)
		rec.Files = map[string]string{}
		rec.Hashes = map[string]string{}
		for ext, b := range map[string][]byte{"pdf": output.PDF, "docx": output.DOCX, "txt": plain} {
			filename := base + "." + ext
			rec.Files[ext] = filename
			rec.Hashes[ext] = fmt.Sprintf("%x", sha256.Sum256(b))
			if err = os.WriteFile(filepath.Join(tmp, filename), b, 0600); err != nil {
				return err
			}
		}
		if err := validatedApproval(rec.Report, rec.Hashes["pdf"]); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "review.json"), b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(root, rec.ID))
}

// A fresh model process handles every pass. Only the completed round's
// artifact and audit are published, by renaming a fully written directory.
func executePipeline(ctx context.Context, db *sql.DB, dir string, rec pipelineRecord, in generationInput, model modelPass) (pipelineRecord, error) {
	key := pipelineDirectory(dir, rec.JobID)
	defer func() { pipelineWork.Lock(); delete(pipelineWork.active, key); pipelineWork.Unlock() }()
	source, err := loadPipelineSource(ctx, db, in, dir)
	var output reviewedResume
	if err == nil {
		progressPhase := func(n int, role string) {
			progress := rec
			role, retry := strings.CutSuffix(role, "_retry")
			progress.Phase = fmt.Sprintf("Round %d of 3 · %s", n, map[string]string{"first_reader": "Reading the résumé without the job posting", "bullet_order": "Applying reviewed bullet order", "writer": "Writing from evidence", "challenger_writer": "Writing an independent alternative", "draft_editor": "Comparing the two drafts against the job", "opening_editor": "Comparing résumé openings", "fact_reviewer": "Independent fact check", "hiring_reviewer": "Independent hiring review", "omission_reviewer": "Checking for stronger job-specific examples"}[role])
			if role == "posting_reader" {
				progress.Phase = "Reading requirements from the employer posting"
			}
			if retry {
				progress.Phase += " (retry after timeout)"
			}
			pipelineWork.Lock()
			pipelineWork.active[key] = progress
			pipelineWork.Unlock()
		}
		output, err = runResumePipeline(ctx, source, desktopWordPaginator, progressPhase, model)
	}
	rec.Report = output.Report
	switch {
	case err != nil:
		rec.Report.Status = "failed"
		rec.Error = err.Error()
		rec.Phase = "Generation stopped"
	case rec.Report.Status == "approved":
		rec.Phase = "Approved by independent review"
	default:
		rec.Phase = "Revision limit reached"
	}
	name := ""
	if len(source.Header) > 0 {
		name = source.Header[0]
	}
	if err = storePipelineRecord(dir, &rec, output, name); err != nil {
		return rec, fmt.Errorf("could not store résumé review: %w", err)
	}
	return rec, nil
}

func pipelineFile(dir string, job int64, id, ext string) (string, []byte, error) {
	if ext != "pdf" && ext != "docx" && ext != "txt" {
		return "", nil, os.ErrNotExist
	}
	r, err := readPipelineRecord(dir, job, id)
	if err != nil {
		return "", nil, err
	}
	return reviewedFileBytes(dir, r, ext)
}

// Verify the exact saved version before serving or recommending an attachment.
func reviewedFileBytes(dir string, r pipelineRecord, ext string) (string, []byte, error) {
	file := r.Files[ext]
	if r.Report.Status != "approved" || file == "" || strings.ContainsAny(file, "/\\:") || filepath.Ext(file) != "."+ext {
		return "", nil, os.ErrNotExist
	}
	if err := validatedApproval(r.Report, r.Hashes["pdf"]); err != nil {
		return "", nil, err
	}
	b, err := os.ReadFile(filepath.Join(pipelineDirectory(dir, r.JobID), r.ID, file))
	if err != nil {
		return "", nil, err
	}
	last := r.Report.Rounds[len(r.Report.Rounds)-1]
	if ext == "docx" && last.Exports != nil && last.Exports.DOCXSHA != r.Hashes[ext] {
		return "", nil, errors.New("Word file fingerprint differs from the parse check")
	}
	if ext == "txt" && last.Exports != nil && last.Exports.TextSHA != "" && last.Exports.TextSHA != r.Hashes[ext] {
		return "", nil, errors.New("plain-text fingerprint differs from the parse check")
	}
	if fmt.Sprintf("%x", sha256.Sum256(b)) != r.Hashes[ext] {
		return "", nil, errors.New("file changed after review")
	}
	return file, b, nil
}
