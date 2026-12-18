# Research archive

Records made while Groundstop was designed and first built. They are history: each says when it
was written and what it was measured on, and none of them is part of the contract, which is
[SPEC.md](../SPEC.md) and [THREAT-MODEL.md](../THREAT-MODEL.md). Measurements were taken on an
M2 Max with 96 GB unless a record says otherwise.

| Date | Record | What it is |
|---|---|---|
| 2026-11-20 | [platform-vetting.md](platform-vetting.md) | Whether to build Groundstop at all, what already existed, and which sandbox to build it on. |
| 2026-11-20 to 2026-12-07 | [findings-and-measurements.md](findings-and-measurements.md) | The working log of the first implementation: boot, memory and file I/O numbers, the gateway designs, the workspace, network modes, the model server, the kit, the eval suite, the browser in the base image, and the decisions each led to. |
| 2026-11-22 | [red-team-2026-11-22.md](red-team-2026-11-22.md) | The red-team pass: about 150 probes by a hostile root guest, the two ways out it found, and how they were closed. |
| 2026-12-04 | [agent-harness-design-patterns.md](agent-harness-design-patterns.md) | How other agent harnesses get the most out of a model, and what that means for pi in a Groundstop sandbox on a local model. |
| 2026-12-08 | [dictation.md](dictation.md) | Local speech-to-text for dictating into the web app: the models (Cohere Transcribe 2 Nano first), Mac runtimes, Nepali, what it costs, how it would fit, and a trial to run before building it. Desk study; memory and one timing of Apple's live transcriber measured. |
| 2026-12-15 | [models-design.md](models-design.md) | The design proposal for models users manage themselves: recipes, runtimes, verified downloads, the check and memory admission. It was built the same day; [../MODELS.md](../MODELS.md) describes what the code does, and the record's first lines list where the two differ. |
| 2026-12-16 | [overnight-runs-2026-12-16.md](overnight-runs-2026-12-16.md) | What the zen-garden, Kathmandu and flight-sim overnight runs (and counts from the other runs) show about the agent's limits, what to build in the image, kit, supervisor and evals, pi 1.10.0, and a GPU for the guest. |
| 2026-12-18 | [qwen4-memory-2026-12-18.md](qwen4-memory-2026-12-18.md) | Qwen4-35B-A3B at 2 bits against 4 bits in the eval suite (the same passes, 73% more tokens), what each served layout really holds in memory (the recipes were far too low), which model each size of Mac gets as a result, and a first look at NemoChonk-Nano-95B-A7B on 96 GB. |
