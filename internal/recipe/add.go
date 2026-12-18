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
	"github.com/outback-yak/groundstop/internal/onboard"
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

// archFact is what this project measured about an architecture on
// llama.cpp that the model's header does not say
// (docs/research/qwen4-memory-2026-12-18.md). A model added from the Hub
// has no measured memory of its own, so its estimate starts from these.
type archFact struct {
	// Lazy is the start of the names of the tensors that llama.cpp reads
	// from the file as it needs them, and so never holds in memory, when it
	// is given Extra. What says in words what they are.
	Lazy  string
	Extra []string
	What  string
	// ContextBytesF16 is what one token of the KV pool was measured to take
	// with an f16 cache, when that is more than the keys and values the
	// header describes.
	ContextBytesF16 int64
}

var archFacts = map[string]archFact{
	// Qwen4's engram table is 11.5 GB in every quant: with these flags it
	// stays on disk (528 KiB of it resident, measured 2026-12-04). Its
	// context held about 56 kB a token of pool between 65,536 and 131,072
	// tokens, and more beyond: the header's keys and values are 20 kB.
	"qwen4exp": {
		Lazy:            "per_layer_token_embd",
		Extra:           []string{"--lazy-mode", "on", "-ot", "per_layer_token_embd=CPU"},
		What:            "engram table",
		ContextBytesF16: 56000,
	},
}

// factFor returns what is known of an architecture on a runtime: only
// llama.cpp, or another build of it, was measured.
func factFor(rt *Runtime, arch string) (archFact, bool) {
	if rt.Name != "llama.cpp" && rt.Like != "llama.cpp" {
		return archFact{}, false
	}
	f, ok := archFacts[arch]
	return f, ok
}

// lazyBytes is how many bytes of these files hold tensors whose names
// start with prefix, read off each file's list of tensors. A file two
// quants share (Unsloth ships one engram shard for several of them) is
// read once: seen keeps the answers by checksum.
func lazyBytes(ctx context.Context, c *hf.Client, repo, revision string, files []hf.File, prefix string, seen map[string]int64) (int64, error) {
	var total int64
	for _, f := range files {
		key := f.SHA256
		if key == "" {
			key = f.Path
		}
		n, ok := seen[key]
		if !ok {
			head, err := c.Head(ctx, repo, revision, f.Path, gguf.MaxHeader)
			if err != nil {
				return 0, err
			}
			meta, err := gguf.ReadTensors(head)
			head.Close()
			if err != nil {
				return 0, fmt.Errorf("%s: %w", f.Path, err)
			}
			n = meta.TensorBytes(f.Size, func(name string) bool { return strings.HasPrefix(name, prefix) })
			seen[key] = n
		}
		total += n
	}
	return total, nil
}

var shardRe = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)

// quants groups a repository's GGUF files (not vision towers or drafts).
// A quant is the files of one folder, or the shards of one file outside a
// folder. It is named after the folder, or after the quantisation in the
// file's name. Two that would share a name stay two: a repository may hold
// IQ3_XXS/ beside a file ...-GSQ-RCO-IQ3_XXS.gguf, which is another model
// file, and taken as one quant the two were served together and sized as
// their sum. The one outside a folder is then named by its whole file name.
func quants(files []hf.File) []Quant {
	type group struct {
		Quant
		stem string // of a quant outside a folder: its file name, without shard and ending
	}
	groups := map[string]*group{}
	for _, f := range files {
		base := path.Base(f.Path)
		lower := strings.ToLower(base)
		if !strings.HasSuffix(lower, ".gguf") || strings.Contains(lower, "mmproj") || strings.HasPrefix(f.Path, "MTP/") || notAModel(lower) {
			continue
		}
		stem := shardRe.ReplaceAllString(base, ".gguf")
		key, g := "file:"+stem, group{Quant: Quant{Name: quantName(stem)}, stem: strings.TrimSuffix(stem, ".gguf")}
		if dir := path.Dir(f.Path); dir != "." {
			key, g = "dir:"+dir, group{Quant: Quant{Name: path.Base(dir)}}
		}
		q := groups[key]
		if q == nil {
			q = &g
			groups[key] = q
		}
		q.Files = append(q.Files, f)
		q.Bytes += f.Size
	}
	named := map[string]int{}
	for _, g := range groups {
		named[strings.ToLower(g.Name)]++
	}
	out := make([]Quant, 0, len(groups))
	for _, g := range groups {
		if g.stem != "" && named[strings.ToLower(g.Name)] > 1 {
			g.Name = g.stem
		}
		sort.Slice(g.Files, func(i, j int) bool { return g.Files[i].Path < g.Files[j].Path })
		out = append(out, g.Quant)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes < out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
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

// unquantisedRe matches the name of a quant that is no quantisation: the
// weights at 16 bits, as trained.
var unquantisedRe = regexp.MustCompile(`(?i)(^|[-_.])B?F16$`)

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
	fact, known := factFor(rt, shape.Arch)
	if known && fact.ContextBytesF16 > perToken {
		res.Notes = append(res.Notes, fmt.Sprintf("context is counted at %d kB a token, which is what %s held for this architecture when measured; its header says %d kB", fact.ContextBytesF16/1000, rt.Name, perToken/1000))
		perToken = fact.ContextBytesF16
	}
	r.Shape = Shape{Arch: shape.Arch, KVBytesPerTokenF16: perToken, Loops: shape.Loops}
	if shape.Loops > 1 {
		r.Shape.Loops = shape.Loops
		res.Notes = append(res.Notes, fmt.Sprintf("the model runs its layers %d times per token: its KV cache is %d times larger and decode slower than its size suggests", shape.Loops, shape.Loops))
	} else {
		r.Shape.Loops = 0
	}
	kv := int64(float64(perToken) * kvRatio(r.Serve.KV) * float64(r.Serve.Pool))

	// What is served beside the quant, and so is in memory with it: a
	// vision tower, at 16 bits when there is a choice, and a draft model
	// when one is named.
	var beside []FileRef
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
			beside = append(beside, FileRef{Role: "mmproj", Repo: opt.Repo, Revision: revision, Path: mm.Path, Size: mm.Size, SHA256: mm.SHA256, GitOID: gitOIDIfSmall(*mm)})
			r.Serve.Images = true
		}
	}
	if opt.Draft != "" {
		df, err := s.draftFile(ctx, c, opt.Draft)
		if err != nil {
			return nil, err
		}
		beside = append(beside, df)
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
	var besideBytes int64
	for _, f := range beside {
		besideBytes += f.Size
	}

	// What of a quant's files the runtime leaves on disk is in the download
	// and not in the memory. It is read off the files' lists of tensors:
	// onDiskOf reads every file of a quant. atLeast reads only the shards
	// after the first, whose headers are a few kB where the first one's
	// holds the vocabulary: it is exact when the tensors are in a shard of
	// their own, as in Unsloth's files, and otherwise says less stays on
	// disk than does, which errs towards a smaller quant.
	seen := map[string]int64{}
	onDiskOf := func(q *Quant) (int64, error) {
		if !known || fact.Lazy == "" {
			return 0, nil
		}
		return lazyBytes(ctx, c, opt.Repo, revision, q.Files, fact.Lazy, seen)
	}
	atLeast := func(q *Quant) (int64, error) {
		if !known || fact.Lazy == "" {
			return 0, nil
		}
		return lazyBytes(ctx, c, opt.Repo, revision, q.Files[1:], fact.Lazy, seen)
	}

	// The quant: the one asked for, else the largest that fits in the share
	// of memory models may use, with its KV pool, what is served beside it
	// and 1 GiB for the runtime's buffers.
	var q *Quant
	budget := opt.MemoryBytes * onboard.SharePercent / 100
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
		fits := func(q *Quant, onDisk int64) bool {
			return budget == 0 || q.Bytes-onDisk+besideBytes+kv+1<<30 <= budget
		}
		wide := func(q *Quant) bool { return strings.HasPrefix(strings.ToUpper(q.Name), "F32") }
		// The weights as they were trained (F16, BF16) are not a
		// quantisation: they are taken only when nothing smaller fits, as
		// in a repository that has nothing else. With Qwen4's table left on
		// disk they would otherwise fit a 96 GB Mac, as a download of 113 GB
		// that serves no better than 8 bits.
		for _, unquantised := range []bool{false, true} {
			for i := range qs {
				if wide(&qs[i]) || unquantisedRe.MatchString(qs[i].Name) != unquantised {
					continue
				}
				n, err := atLeast(&qs[i])
				if err != nil {
					return nil, err
				}
				if fits(&qs[i], n) {
					q = &qs[i]
				}
			}
			if q != nil {
				break
			}
		}
		// Nothing fits when the first file of every quant is taken to be
		// held in memory whole. A quant in one file may have the tensors
		// that stay on disk inside it: read them, smallest first, for as
		// long as they fit.
		if q == nil && known && fact.Lazy != "" {
			for i := range qs {
				if wide(&qs[i]) {
					continue
				}
				n, err := onDiskOf(&qs[i])
				if err != nil {
					return nil, err
				}
				if !fits(&qs[i], n) {
					break
				}
				q = &qs[i]
			}
		}
		if q == nil {
			return nil, fmt.Errorf("even the smallest quant of %s (%s, %s) and its KV cache do not fit in this computer's memory; try --context or --lanes smaller, or --quant", opt.Repo, qs[0].Name, human(qs[0].Bytes))
		}
	}
	onDisk, err := onDiskOf(q)
	if err != nil {
		return nil, err
	}
	for _, f := range q.Files {
		r.Files = append(r.Files, FileRef{Role: "model", Repo: opt.Repo, Revision: revision, Path: f.Path, Size: f.Size, SHA256: f.SHA256, GitOID: gitOIDIfSmall(f)})
	}
	r.Files = append(r.Files, beside...)
	if onDisk > 0 {
		r.Shape.OnDiskBytes = onDisk
		r.Serve.Extra = append(r.Serve.Extra, fact.Extra...)
		res.Notes = append(res.Notes, fmt.Sprintf("its %s, %s of the files, stays on disk (%s) and is not counted as memory", fact.What, human(onDisk), strings.Join(fact.Extra, " ")))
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
	if onDisk > 0 {
		r.Note += fmt.Sprintf(" Its %s (%s) stays on disk and is not counted as memory.", fact.What, human(onDisk))
	}
	r.Agent = agentEntry(shape, tmpl, r)
	if !tmpl.Tools {
		res.Notes = append(res.Notes, "its chat template says nothing about tools: an agent may not be able to call any")
	}
	r.normalise(rt)
	if err := r.Validate(rt); err != nil {
		return nil, err
	}
	// A model that fills the share leaves the sandboxes nothing: they run
	// in what the model leaves of it.
	if room := budget - r.MemoryBytes(); budget > 0 && room < onboard.SandboxMost {
		res.Notes = append(res.Notes, fmt.Sprintf("it takes about %s of the %s that models may use on this computer, which leaves no room for a sandbox (%s at its most); "+
			"a smaller quant (--quant), fewer lanes or less context (--lanes, --context), or no vision tower (--no-images) leave more",
			human(r.MemoryBytes()), human(budget), human(onboard.SandboxMost)))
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
