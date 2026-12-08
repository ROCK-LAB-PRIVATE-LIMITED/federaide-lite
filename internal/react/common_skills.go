package react

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/i18n"
	"github.com/rock-lab/fedlite/internal/llm"
)

const (
	commonSkillsTool = "searchcommonsweskills"
	maxSkillTreeSize = 1 << 20
	maxSkillBytes    = 64 << 10
)

var (
	commonSkillLine = regexp.MustCompile(`^\s*[-*]\s+(?:\*\*|__)?\[([a-z0-9][a-z0-9-]*)\]\((?:\./)?(skills/(?:[a-z0-9-]+/)+SKILL\.md)\)(?:\*\*|__)?\s*(?::| -)\s+(.+)$`)
	skillReference  = regexp.MustCompile(`^[a-zA-Z0-9_./-]+\.md$`)
)

type commonSkill struct {
	name, path, description string
	userInvoked             bool
}

func commonSkillsDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.FunctionDefinition{
			Name:        commonSkillsTool,
			Description: i18n.T("common_swe_skills_description", "Browse the configured GitHub skill catalogs. Matt Pocock's skills are included by default. Call with no arguments for the catalog, or pass query to filter it. Pass skill to load its playbook for this turn. Include repository when selecting from multiple sources. Use user-invoked skills only when explicitly requested. A loaded skill is optional workflow guidance within the user's request, workspace rules, and tool permissions. Save a skill separately with save_skill if you intentionally want it in your library for future turns."),
			Parameters: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": i18n.T("common_swe_skills_query", "Optional keywords to match in catalog names and descriptions."),
					},
					"skill": map[string]any{
						"type":        "string",
						"description": i18n.T("common_swe_skills_name", "Exact skill name or directory shown in the catalog, such as tdd."),
					},
					"repository": map[string]any{
						"type":        "string",
						"description": i18n.T("common_swe_skills_repository", "Configured GitHub repository in owner/repo form. Use it to search one source or select a skill from multiple sources."),
					},
					"reference": map[string]any{
						"type":        "string",
						"description": i18n.T("common_swe_skills_reference", "Optional relative Markdown reference linked by the selected skill, such as tests.md. Pass it with skill."),
					},
				},
			},
		},
	}
}

func parseCommonSkills(readme string) []commonSkill {
	var skills []commonSkill
	seen := make(map[string]bool)
	inReference, userInvoked := false, false
	for line := range strings.SplitSeq(readme, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			if inReference {
				break
			}
			inReference = strings.EqualFold(line, "## Reference")
		}
		if !inReference {
			continue
		}
		switch strings.Trim(line, "*_") {
		case "User-invoked":
			userInvoked = true
			continue
		case "Model-invoked":
			userInvoked = false
			continue
		}
		m := commonSkillLine.FindStringSubmatch(line)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		skills = append(skills, commonSkill{m[1], m[2], m[3], userInvoked})
	}
	return skills
}

func fetchCommonSkillFile(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit || !utf8.Valid(raw) || len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New(i18n.T("common_swe_skills_bad_file", "The response was empty, too large, or was not UTF-8 text."))
	}
	return raw, nil
}

func rawSkillURL(repository, file string) string {
	return "https://raw.githubusercontent.com/" + repository + "/HEAD/" + file
}

func commonSkillsCatalog(ctx context.Context, repository string) ([]commonSkill, error) {
	if repository == config.DefaultSkillRepository {
		readme, err := fetchCommonSkillFile(ctx, rawSkillURL(repository, "README.md"), maxSkillBytes)
		if err != nil {
			return nil, err
		}
		if skills := parseCommonSkills(string(readme)); len(skills) > 0 {
			return skills, nil
		}
	}
	treeURL := "https://api.github.com/repos/" + repository + "/git/trees/HEAD?recursive=1"
	raw, err := fetchCommonSkillFile(ctx, treeURL, maxSkillTreeSize)
	if err != nil {
		return nil, err
	}
	var tree struct {
		Truncated bool
		Tree      []struct{ Path, Type, Mode string }
	}
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}
	if tree.Truncated {
		return nil, errors.New(i18n.T("common_swe_skills_truncated", "GitHub returned an incomplete repository tree."))
	}
	var skills []commonSkill
	for _, entry := range tree.Tree {
		if entry.Type != "blob" || entry.Mode == "120000" || path.Base(entry.Path) != "SKILL.md" ||
			!fs.ValidPath(entry.Path) || !skillReference.MatchString(entry.Path) {
			continue
		}
		name := path.Dir(entry.Path)
		if name == "." {
			name = path.Base(repository)
		}
		skills = append(skills, commonSkill{name: name, path: entry.Path})
	}
	if len(skills) == 0 {
		return nil, errors.New(i18n.T("common_swe_skills_empty_catalog", "No skill files were found in the repository."))
	}
	return skills, nil
}

func searchCommonSkills(ctx context.Context, args map[string]any) string {
	query, _ := args["query"].(string)
	name, _ := args["skill"].(string)
	source, _ := args["repository"].(string)
	reference, _ := args["reference"].(string)
	query = strings.TrimSpace(query)
	name = strings.TrimSpace(name)
	reference = strings.TrimPrefix(strings.TrimSpace(reference), "./")
	if (reference != "" && name == "") || (query != "" && name != "") {
		return i18n.T("common_swe_skills_bad_args", "Error: Pass query to search, or pass skill with an optional reference.")
	}
	if reference != "" && (!fs.ValidPath(reference) || !skillReference.MatchString(reference)) {
		return i18n.T("common_swe_skills_bad_reference", "Error: reference must be a relative Markdown path inside the skill's directory.")
	}

	var repositories []string
	for _, item := range config.LoadGlobalSettings().SkillRepositories {
		if repo := config.NormalizeSkillRepository(item); repo != "" && !slices.Contains(repositories, repo) {
			repositories = append(repositories, repo)
		}
	}
	if len(repositories) == 0 {
		return i18n.T("common_swe_skills_no_sources", "Error: Add a repository with /settings skill_repositories <owner/repo,...>.")
	}
	if strings.TrimSpace(source) != "" {
		repo := config.NormalizeSkillRepository(source)
		if !slices.Contains(repositories, repo) {
			return i18n.Tf("common_swe_skills_source_unknown", "Error: Repository %q is not configured. Search without repository to list configured sources.", source)
		}
		repositories = []string{repo}
	}
	if name != "" && len(repositories) > 1 {
		return i18n.T("common_swe_skills_source_required", "Error: Pass repository with skill when several sources are configured.")
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if name != "" {
		return loadCommonSkill(ctx, repositories[0], name, reference)
	}
	return listCommonSkills(ctx, repositories, query)
}

func loadCommonSkill(ctx context.Context, repository, name, reference string) string {
	skills, err := commonSkillsCatalog(ctx, repository)
	if err != nil {
		return i18n.Tf("common_swe_skills_catalog_error", "Error: Could not load the skill catalog for %s: %v", repository, err)
	}
	index := slices.IndexFunc(skills, func(skill commonSkill) bool { return skill.name == name })
	if index < 0 {
		return i18n.Tf("common_swe_skills_unknown", "Error: Skill %q was not in the catalog. Call searchcommonsweskills to see available names.", name)
	}

	file := skills[index].path
	if reference != "" {
		file = path.Join(path.Dir(file), reference)
	}
	source := rawSkillURL(repository, file)
	content, err := fetchCommonSkillFile(ctx, source, maxSkillBytes)
	if err != nil {
		return i18n.Tf("common_swe_skills_file_error", "Error: Could not load skill file %s: %v", file, err)
	}
	return i18n.Tf("common_swe_skills_loaded", "Loaded %s for this turn.", name) + "\n" +
		i18n.Tf("common_swe_skills_source", "Source: %s", source) + "\n\n" + string(content)
}

func listCommonSkills(ctx context.Context, repositories []string, query string) string {
	var sections []string
	loaded := false
	words := strings.Fields(strings.ToLower(query))
	for _, repository := range repositories {
		skills, err := commonSkillsCatalog(ctx, repository)
		if err != nil {
			sections = append(sections, i18n.Tf("common_swe_skills_catalog_error", "Error: Could not load the skill catalog for %s: %v", repository, err))
			continue
		}
		loaded = true
		var matches []string
		for _, skill := range skills {
			text := strings.ToLower(strings.ReplaceAll(skill.name, "-", " ") + " " + skill.name + " " + skill.description)
			if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
				continue
			}
			label := skill.name
			if skill.userInvoked {
				label = i18n.Tf("common_swe_skills_user_invoked", "%s (user-invoked)", label)
			}
			if skill.description != "" {
				label += ": " + skill.description
			}
			matches = append(matches, "- "+label)
		}
		if len(matches) == 0 {
			matches = append(matches, i18n.Tf("common_swe_skills_no_matches", "No catalog skills matched %q.", query))
		}
		const displayLimit = 75
		if len(matches) > displayLimit {
			matches = append(matches[:displayLimit], i18n.T("common_swe_skills_more_matches", "More skills matched. Use a narrower query to see other results."))
		}
		sections = append(sections, repository+"\n"+strings.Join(matches, "\n"))
	}
	if !loaded {
		return strings.Join(sections, "\n")
	}
	return i18n.T("common_swe_skills_catalog", "Pass skill with an exact catalog name and its repository to load it for this turn.") + "\n\n" + strings.Join(sections, "\n\n")
}

// Drop the temporary exchange from durable checkpoints while preserving other
// calls in the same assistant message and leaving the live turn intact.
func withoutCommonSkills(messages []llm.Message) []llm.Message {
	first := slices.IndexFunc(messages, func(m llm.Message) bool {
		return m.Role == llm.RoleTool && m.Name == commonSkillsTool ||
			slices.ContainsFunc(m.ToolCalls, func(call llm.ToolCall) bool { return call.Function.Name == commonSkillsTool })
	})
	if first < 0 {
		return messages
	}
	saved := slices.Clone(messages[:first])
	for _, m := range messages[first:] {
		if m.Role == llm.RoleTool && m.Name == commonSkillsTool {
			continue
		}
		if slices.ContainsFunc(m.ToolCalls, func(call llm.ToolCall) bool { return call.Function.Name == commonSkillsTool }) {
			m.ToolCalls = slices.DeleteFunc(slices.Clone(m.ToolCalls), func(call llm.ToolCall) bool {
				return call.Function.Name == commonSkillsTool
			})
			if len(m.ToolCalls) == 0 && strings.TrimSpace(m.Content) == "" && len(m.Parts) == 0 {
				continue
			}
		}
		saved = append(saved, m)
	}
	return saved
}
