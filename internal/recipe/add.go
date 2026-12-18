package recipe

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/outback-yak/groundstop/internal/gguf"
	"github.com/outback-yak/groundstop/internal/hf"
)

// AddOptions describe a model to add from the Hub.
type AddOptions struct {
	Repo     string // owner/name of a GGUF repository
	Revision string // a commit; "" pins the newest
	Quant    string // such as Q4_K_M or UD-Q4_K_XL; "" picks the largest that fits
	ID       string // the recipe's id; "" derives one
	Runtime  string // "" is llama.cpp
	Context  int    // per lane; "" is the smaller of 65536 and what the model was trained to
	Lanes    int
	KV       string
	Draft    string // owner/name of a draft GGUF repository, optional
	NoImages bool
	// MemoryBytes is the computer's memory; the quant picked leaves room.
	MemoryBytes int64
}

// AddResult is a recipe made from the Hub, not yet saved, with what was
// found along the way.
type AddResult struct {
	Recipe   *Recipe
	Quants   []Quant  // every quant of the repository
	Notes    []string // things the user should know
	Supports string   // whether the runtime serves the architecture
}

// Quant is one quantisation of a repository: its files, in shard order.
type Quant struct {
	Name  string
	Files []hf.File
	Bytes int64
}

var shardRe = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)

// quants groups a repository's GGUF files (not vision towers or drafts).
func quants(files []hf.File) []Quant {
	byName := map[string]*Quant{}
	for _, f := range files {
		base := path.Base(f.Path)
		lower := strings.ToLower(base)
		if !strings.HasSuffix(lower, ".gguf") || strings.Contains(lower, "mmproj") || strings.HasPrefix(f.Path, "MTP/") || notAModel(lower) {
			continue
		}
		stem := shardRe.ReplaceAllString(base, ".gguf")
		name := quantName(stem)
		if dir := path.Dir(f.Path); dir != "." {
			name = path.Base(dir)
		}
		q := byName[name]
		if q == nil {
			q = &Quant{Name: name}
			byName[name] = q
		}
		q.Files = append(q.Files, f)
		q.Bytes += f.Size
	}
	out := make([]Quant, 0, len(byName))
	for _, q := range byName {
		sort.Slice(q.Files, func(i, j int) bool { return q.Files[i].Path < q.Files[j].Path })
		out = append(out, *q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes < out[j].Bytes })
	return out
}

// notAModel says whether a GGUF file a repository ships beside the model is
// something else: a draft model for speculative decoding (ggml-org's
// eagle3-gpt-oss-20b-Q8_0.gguf) or an importance matrix (bartowski's
// *-imatrix.gguf). Taken for a quant, such a file was often the smallest, so
// its header was read for the model's shape: the KV cache came out as a
// draft's, or as nothing at all.
func notAModel(lowerBase string) bool {
	if strings.HasPrefix(lowerBase, "eagle") || strings.HasPrefix(lowerBase, "dflash") {
		return true
	}
	for _, s := range []string{"imatrix", "-draft", "_draft", "-dflash"} {
		if strings.Contains(lowerBase, s) {
			return true
		}
	}
	return false
}

var quantRe = regexp.MustCompile(`(?i)((?:UD-)?(?:I?Q\d+(?:_[A-Z0-9]+)*|BF16|F16|F32|MXFP4(?:_MOE)?))\.gguf$`)

func quantName(file string) string {
	if m := quantRe.FindStringSubmatch(file); m != nil {
		return m[1]
	}
	return strings.TrimSuffix(file, ".gguf")
}

var idClean = regexp.MustCompile(`[^a-z0-9_-]+`)

func deriveID(repo, quant string) string {
	name := strings.ToLower(path.Base(repo))
	name = strings.TrimSuffix(strings.TrimSuffix(name, "-gguf"), "_gguf")
	name = idClean.ReplaceAllString(name, "-")
	q := idClean.ReplaceAllString(strings.ToLower(quant), "-")
	q = strings.TrimPrefix(q, "ud-")
	id := strings.Trim(name+"-"+q, "-")
	if len(id) > 32 {
		id = strings.Trim(id[:32], "-")
	}
	return id
}

// Add makes a recipe for a GGUF repository of the Hub: it lists the files,
// picks a quant, reads the model's header without downloading the model,
// sizes its KV cache, and works out from the chat template how an agent
// asks it to think.
func (s Store) Add(ctx context.Context, c *hf.Client, opt AddOptions) (*AddResult, error) {
	if !hf.ValidRepo(opt.Repo) {
		return nil, fmt.Errorf("%q is not a repository of the Hub (owner/name)", opt.Repo)
	}
	revision := opt.Revision
	if revision == "" {
		var err error
		if revision, err = c.Commit(ctx, opt.Repo); err != nil {
			return nil, err
		}
	}
	files, err := c.Tree(ctx, opt.Repo, revision)
	if err != nil {
		return nil, err
	}
	qs := quants(files)
	if len(qs) == 0 {
		return nil, fmt.Errorf("%s has no GGUF files; Groundstop's runtimes serve GGUF (a Splash or MLX model is added by writing its recipe)", opt.Repo)
	}
	res := &AddResult{Quants: qs}
	runtimeName := opt.Runtime
	if runtimeName == "" {
		runtimeName = "llama.cpp"
	}
	rts := s.Runtimes()
	rt, err := rts.Find(runtimeName)
	if err != nil {
		return nil, err
	}
	if rt.External {
		return nil, fmt.Errorf("an external runtime serves models you run yourself; write its recipe with url = ... instead")
	}

	// The header of the first file of a quant says the shape of all of
	// them; read the smallest quant's, it is the same model.
	head, err := c.Head(ctx, opt.Repo, revision, qs[0].Files[0].Path, gguf.MaxHeader)
	if err != nil {
		return nil, err
	}
	meta, err := gguf.Read(head)
	head.Close()
	if err != nil {
		return nil, fmt.Errorf("%s: reading the model's header: %w", qs[0].Files[0].Path, err)
	}
	shape := meta.Shape()
	if shape.Arch == "" {
		return nil, fmt.Errorf("%s: its header names no architecture, so it is not a model Groundstop can size; write the recipe by hand", qs[0].Files[0].Path)
	}
	tmpl := gguf.ReadTemplate(shape.ChatTemplate)
	res.Supports = rts.Supports(rt, shape.Arch)
	switch res.Supports {
	case "no":
		res.Notes = append(res.Notes, fmt.Sprintf("the installed %s does not know the architecture %q: the model will not load until a newer version is installed (groundstop runtime ls)", rt.Name, shape.Arch))
	case "unknown":
		res.Notes = append(res.Notes, fmt.Sprintf("whether %s serves the architecture %q is not known until it is tried: groundstop model check", rt.Name, shape.Arch))
	}

	r := &Recipe{Runtime: rt.Name, Source: "new"}
	r.Serve.Lanes = opt.Lanes
	if r.Serve.Lanes == 0 {
		r.Serve.Lanes = 4
	}
	r.Serve.Context = opt.Context
	if r.Serve.Context == 0 {
		r.Serve.Context = 65536
		if shape.TrainedCtx > 0 && int(shape.TrainedCtx) < r.Serve.Context {
			r.Serve.Context = int(shape.TrainedCtx)
		}
	}
	if shape.TrainedCtx > 0 && int64(r.Serve.Context) > shape.TrainedCtx {
		res.Notes = append(res.Notes, fmt.Sprintf("context %d is more than the %d tokens the model was trained for", r.Serve.Context, shape.TrainedCtx))
	}
	r.Serve.Pool = r.Serve.Context * 2
	if r.Serve.Lanes == 1 {
		r.Serve.Pool = r.Serve.Context
	}
	r.Serve.KV = opt.KV
	if r.Serve.KV == "" {
		r.Serve.KV = rt.KV[0]
	}
	perToken := shape.KVBytesPerToken("f16")
	r.Shape = Shape{Arch: shape.Arch, KVBytesPerTokenF16: perToken, Loops: shape.Loops}
	if shape.Loops > 1 {
		r.Shape.Loops = shape.Loops
		res.Notes = append(res.Notes, fmt.Sprintf("the model runs its layers %d times per token: its KV cache is %d times larger and decode slower than its size suggests", shape.Loops, shape.Loops))
	} else {
		r.Shape.Loops = 0
	}
	kv := int64(float64(perToken) * kvRatio(r.Serve.KV) * float64(r.Serve.Pool))

	// The quant: the one asked for, else the largest that leaves 15% of
	// memory and its KV pool free.
	var q *Quant
	if opt.Quant != "" {
		for i := range qs {
			if strings.EqualFold(qs[i].Name, opt.Quant) {
				q = &qs[i]
			}
		}
		if q == nil {
			names := make([]string, len(qs))
			for i, x := range qs {
				names[i] = x.Name
			}
			return nil, fmt.Errorf("%s has no quant %q; it has %s", opt.Repo, opt.Quant, strings.Join(names, ", "))
		}
	} else {
		budget := opt.MemoryBytes * 85 / 100
		for i := range qs {
			if budget == 0 || qs[i].Bytes+kv+1<<30 <= budget {
				if strings.HasPrefix(strings.ToUpper(qs[i].Name), "F32") {
					continue
				}
				q = &qs[i]
			}
		}
		if q == nil {
			return nil, fmt.Errorf("even the smallest quant of %s (%s, %s) and its KV cache do not fit in this computer's memory; try --context or --lanes smaller, or --quant", opt.Repo, qs[0].Name, human(qs[0].Bytes))
		}
	}
	for _, f := range q.Files {
		r.Files = append(r.Files, FileRef{Role: "model", Repo: opt.Repo, Revision: revision, Path: f.Path, Size: f.Size, SHA256: f.SHA256, GitOID: gitOIDIfSmall(f)})
	}

	// A vision tower, at 16 bits when there is a choice.
	if !opt.NoImages {
		var mm *hf.File
		for i := range files {
			b := strings.ToLower(path.Base(files[i].Path))
			if strings.Contains(b, "mmproj") && strings.HasSuffix(b, ".gguf") {
				if mm == nil || strings.Contains(b, "f16") && !strings.Contains(b, "bf16") {
					mm = &files[i]
				}
			}
		}
		if mm != nil {
			r.Files = append(r.Files, FileRef{Role: "mmproj", Repo: opt.Repo, Revision: revision, Path: mm.Path, Size: mm.Size, SHA256: mm.SHA256, GitOID: gitOIDIfSmall(*mm)})
			r.Serve.Images = true
		}
	}

	// A draft model, when one is named.
	if opt.Draft != "" {
		df, err := s.draftFile(ctx, c, opt.Draft)
		if err != nil {
			return nil, err
		}
		r.Files = append(r.Files, df)
		r.Serve.Draft = "dflash2"
		if strings.Contains(strings.ToLower(opt.Draft), "dflash") && !strings.Contains(strings.ToLower(opt.Draft), "dflash2") {
			r.Serve.Draft = "dflash"
		}
		r.Serve.DraftMax = 8
	} else if !rt.IsUser() && rt.Name == "llama.cpp" {
		r.Serve.Ngram = true // free speed on agent edits
		if found, err := c.Search(ctx, "", strings.TrimSuffix(strings.TrimSuffix(path.Base(opt.Repo), "-GGUF"), "-gguf")+" dflash", 5); err == nil {
			for _, m := range found {
				if strings.Contains(strings.ToLower(m.ID), "gguf") {
					res.Notes = append(res.Notes, "a draft model may speed it up: groundstop model add "+opt.Repo+" --draft "+m.ID)
					break
				}
			}
		}
	}

	r.ID = opt.ID
	if r.ID == "" {
		r.ID = deriveID(opt.Repo, q.Name)
	}
	name := strings.ToLower(path.Base(opt.Repo))
	name = strings.TrimSuffix(strings.TrimSuffix(name, "-gguf"), "_gguf")
	r.Model = name
	r.Label = fmt.Sprintf("%s %s · %s", path.Base(strings.TrimSuffix(opt.Repo, "-GGUF")), q.Name, rt.Name)
	r.Note = fmt.Sprintf("Added from %s at %s.", opt.Repo, revision[:min(12, len(revision))])
	r.Agent = agentEntry(shape, tmpl, r)
	if !tmpl.Tools {
		res.Notes = append(res.Notes, "its chat template says nothing about tools: an agent may not be able to call any")
	}
	r.normalise(rt)
	if err := r.Validate(rt); err != nil {
		return nil, err
	}
	res.Recipe = r
	return res, nil
}

func gitOIDIfSmall(f hf.File) string {
	if f.SHA256 == "" {
		return f.GitOID
	}
	return ""
}

func (s Store) draftFile(ctx context.Context, c *hf.Client, repo string) (FileRef, error) {
	rev, err := c.Commit(ctx, repo)
	if err != nil {
		return FileRef{}, err
	}
	files, err := c.Tree(ctx, repo, rev)
	if err != nil {
		return FileRef{}, err
	}
	qs := quants(files)
	if len(qs) == 0 {
		return FileRef{}, fmt.Errorf("%s has no GGUF draft", repo)
	}
	// The draft at 8 bits when there is one: a draft must agree with its
	// target, and it is small.
	pick := qs[len(qs)-1]
	for _, q := range qs {
		if strings.Contains(strings.ToUpper(q.Name), "Q8") {
			pick = q
		}
	}
	f := pick.Files[0]
	return FileRef{Role: "draft", Repo: repo, Revision: rev, Path: f.Path, Size: f.Size, SHA256: f.SHA256, GitOID: gitOIDIfSmall(f)}, nil
}

// agentEntry is what an agent is told about a model added from the Hub,
// in the catalog's keys: the template's thinking switch, wired to pi's.
func agentEntry(shape gguf.Shape, t gguf.Template, r *Recipe) map[string]any {
	e := map[string]any{
		"about":             fmt.Sprintf("%s, added from the Hub.", firstNonEmpty(shape.Name, r.Model)),
		"context_window":    r.Serve.Context,
		"max_output_tokens": 32768,
		"images":            r.Serve.Images,
	}
	pi := map[string]any{}
	if r.Serve.Temperature != nil {
		pi["samplingParams"] = map[string]any{"temperature": *r.Serve.Temperature}
	}
	if t.EnableThinking {
		kwargs := map[string]any{"enable_thinking": map[string]any{"$var": "thinking.enabled"}}
		if t.ReasoningEffort {
			kwargs["reasoning_effort"] = map[string]any{"$var": "thinking.effort", "omitWhenOff": true}
		}
		if t.PreserveThinking {
			kwargs["preserve_thinking"] = true
		}
		pi["reasoning"] = true
		pi["compat"] = map[string]any{"thinkingFormat": "chat-template", "chatTemplateKwargs": kwargs}
		e["thinking_budgets"] = map[string]any{"minimal": 1024, "low": 4096, "medium": 8192, "high": 16384}
	}
	if len(pi) > 0 {
		e["pi"] = pi
	}
	return e
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
