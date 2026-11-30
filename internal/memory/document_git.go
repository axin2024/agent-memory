package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type DocumentRepository struct {
	Directory string `json:"directory"`
	Tenant    string `json:"tenant"`
	Space     string `json:"space"`
}

type DocumentRepositories map[string]DocumentRepository

func ParseDocumentRepositories(raw string) (DocumentRepositories, error) {
	result := DocumentRepositories{}
	if strings.TrimSpace(raw) != "" && json.Unmarshal([]byte(raw), &result) != nil {
		return nil, fmt.Errorf("%w: expected the document repository configuration object", ErrInput)
	}
	for id, repo := range result {
		if !validID(id) || !validID(repo.Tenant) || !validID(repo.Space) || !filepath.IsAbs(repo.Directory) {
			return nil, fmt.Errorf("%w: invalid document repository configuration", ErrInput)
		}
	}
	return result, nil
}

type DocumentParagraph struct {
	Anchor string `json:"anchor"`
	Title  string `json:"heading,omitempty"`
	Index  int    `json:"index"`
	Start  int    `json:"start_line"`
	End    int    `json:"end_line"`
	Text   string `json:"text"`
	Digest string `json:"sha256"`
}

type documentFile struct {
	Path, Blob, Digest string
	Paragraphs         []DocumentParagraph
}

var (
	gitBranch = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,159}$")
	gitObject = regexp.MustCompile("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")
	docPath   = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9._ /-]{0,239}$")
)

func safeBranch(value string) bool {
	if !gitBranch.MatchString(value) || strings.Contains(value, "..") {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func safeDocumentPath(value string) bool {
	return docPath.MatchString(value) && path.Clean(value) == value &&
		!slices.Contains(strings.Split(value, "/"), "..") && !strings.ContainsAny(value, "\r\n")
}

func gitDocumentRead(ctx context.Context, directory string, limit int64, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", directory}, args...)...)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(value), "GIT_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C")
	stderr := bytes.Buffer{}
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	if err != nil || int64(len(data)) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("%w: document size limit", ErrInput)
	}
	if err = cmd.Wait(); err != nil {
		diagnostic := strings.ToLower(stderr.String())
		for _, refusal := range []string{"permission denied", "access is denied", "operation not permitted", "dubious ownership"} {
			if strings.Contains(diagnostic, refusal) {
				return nil, ErrDenied
			}
		}
		return nil, err
	}
	return data, nil
}

func documentSnapshot(ctx context.Context, repo DocumentRepository, branch string, prefixes []string, cursor string) (string, []documentFile, error) {
	if _, err := os.Stat(repo.Directory); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", nil, ErrDenied
		}
		return "", nil, err
	}
	if _, err := os.Stat(filepath.Join(repo.Directory, ".git")); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", nil, ErrDenied
		}
		if _, bareErr := os.Stat(filepath.Join(repo.Directory, "HEAD")); bareErr != nil {
			if errors.Is(bareErr, fs.ErrPermission) {
				return "", nil, ErrDenied
			}
			return "", nil, errors.New("document repository root unavailable")
		}
	}
	commit, err := gitDocumentRead(ctx, repo.Directory, 128, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if errors.Is(err, ErrDenied) {
		return "", nil, err
	}
	revision := strings.TrimSpace(string(commit))
	if err != nil || !gitObject.MatchString(revision) {
		return "", nil, errors.New("document branch unavailable")
	}
	if revision == cursor {
		return revision, nil, nil
	}
	listing, err := gitDocumentRead(ctx, repo.Directory, 2<<20, append([]string{"ls-tree", "-r", "-z", revision, "--"}, prefixes...)...)
	if err != nil {
		return "", nil, err
	}
	files := []documentFile{}
	for record := range bytes.SplitSeq(listing, []byte{0}) {
		header, name, ok := strings.Cut(string(record), "\t")
		ext := strings.ToLower(path.Ext(name))
		if !ok || ext != ".md" && ext != ".txt" {
			continue
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" || fields[0] == "120000" {
			continue
		}
		if !safeDocumentPath(name) || !gitObject.MatchString(fields[2]) || len(files) >= 200 {
			return "", nil, fmt.Errorf("%w: document path or count", ErrInput)
		}
		raw, err := gitDocumentRead(ctx, repo.Directory, 32768, "cat-file", "blob", fields[2])
		if err != nil {
			return "", nil, err
		}
		if !utf8.Valid(raw) || bytes.ContainsRune(raw, 0) {
			return "", nil, fmt.Errorf("%w: document UTF-8", ErrInput)
		}
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		paragraphs := parseDocumentParagraphs(text)
		files = append(files, documentFile{Path: name, Blob: fields[2], Digest: hash(text), Paragraphs: paragraphs})
	}
	return revision, files, nil
}

func parseDocumentParagraphs(text string) []DocumentParagraph {
	result := []DocumentParagraph{}
	titleCounts := map[string]int{}
	heading, section, index := "", "", 0
	lines := []string{}
	first, last := 0, 0
	flush := func() {
		if len(lines) == 0 {
			return
		}
		index++
		body := strings.Join(lines, "\n")
		anchor := hash(fmt.Sprintf("%s/%d", section, index))[:32]
		result = append(result, DocumentParagraph{Anchor: anchor, Title: heading, Index: index, Start: first, End: last, Text: body, Digest: hash(body)})
		lines = lines[:0]
	}
	for at, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if title, found := strings.CutPrefix(strings.TrimLeft(line, "#"), " "); found && strings.HasPrefix(line, "#") {
			flush()
			heading = strings.TrimSpace(title)
			titleCounts[heading]++
			section = fmt.Sprintf("%s/%d", heading, titleCounts[heading])
			index = 0
			continue
		}
		if line == "" {
			flush()
			continue
		}
		if len(lines) == 0 {
			first = at + 1
		}
		lines = append(lines, line)
		last = at + 1
	}
	flush()
	return result
}
