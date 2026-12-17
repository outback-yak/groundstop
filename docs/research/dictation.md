# Dictation: local speech-to-text in the web app

Date: 2026-12-08, the day after Cohere released Transcribe 2 and Transcribe 2 Nano. A desk study,
apart from one timing of Apple's live transcriber (section
[Live transcription](#live-transcription)). Marks used below: *vendor* is a number the maker of the
model or runtime published about itself; *third party* is someone else's measurement; *estimate*
is my arithmetic from published sizes; *measured* was read on the M2 Max (96 GB) at 2026-12-08
while it served Qwen4-35B-A3B on Splash (400k context, 8 slots) with two sandboxes running, on
battery. Every port of Transcribe 2 was hours old when this was written.

## The answer

Dictation is viable, cheap, and fits Groundstop without touching the guest.

- **Model: Cohere Transcribe 2 Nano** (450M parameters, Apache 2.0). It is the most accurate open
  model under 1B on the Open ASR Leaderboard (5.77% average WER against Parakeet TDT 0.6B v3's
  6.95 and Whisper large-v3's 8.24, *vendor*), it has a `clean` mode that drops fillers and
  repeats ("which suits dictation", says its card), and within a day of release it had ports to
  the Neural Engine (Core ML), to MLX and to GGUF.
- **Where it runs: the Neural Engine, not the GPU.** The agent's model owns the GPU, and dictation
  arrives in bursts exactly when an agent may be in a long prefill. FluidAudio's Core ML port runs
  Nano's encoder in 41 ms per 35-second window on the Neural Engine against 141 ms on the GPU, and
  a 23.7-second clip in 0.37 s, on an M5 Pro (*vendor*). On the Neural Engine the two never
  compete.
- **Cost: about 0.5 GB on disk and roughly 1 GB of memory while loaded** (*estimate*, from the
  8-bit Core ML build's 345 MB encoder and 160 MB decoder), against about 3.5 GiB for one running
  sandbox (*measured*). Loaded on the first press, unloaded after ten idle minutes.
- **Shape: push-to-talk, text in the composer.** Transcribe 2 has no streaming: text appears when
  you let go, not while you speak. With the speeds above that is a fraction of a second for a
  typical 5 to 15 second request, which is what the dictation apps people like already do.

Two things it does not do. It knows 14 languages, and **neither Nepali nor Hindi is among them**;
no small local model handles Nepali well yet (section [Languages](#languages)). And it takes no
prompt or word list, so project names and identifiers come out as ordinary words unless a second
pass fixes them (section [What the page can do](#what-the-page-can-do-and-the-operating-system-cannot)).

The one number nobody has published is how the Neural Engine port does on an M2 Max while an
agent is busy. [The trial](#a-trial-before-any-code) measures that before any Groundstop code is
written.

## The models

The candidates under about 2B parameters, December 2026. WER is the Open ASR Leaderboard's
English average (v1.18.0, 4 December 2026, nine sets), as printed on Cohere's model card.

| Model | Parameters | WER | Streams? | Languages | Licence | Runs on a Mac with |
|---|---|---|---|---|---|---|
| **Cohere Transcribe 2 Nano** | 450M | 5.77 | No | 14: en fr de it es pt el nl pl zh ja ko vi ar | Apache 2.0 | FluidAudio (Core ML, Neural Engine), mlx-audio, transcribe.cpp and CrispASR (GGUF) |
| Cohere Transcribe 2 | 2B | 4.97 | No | Same 14; much better when speakers switch language (SwitchLingua 7.05 against Nano's 14.91) | Apache 2.0 | Same |
| Qwen3-ASR 1.7B | 1.7B | 6.15 | Chunked re-decoding | 30 plus 22 Chinese dialects; Hindi, not Nepali | Apache 2.0 | mlx-qwen3-asr, mlx-audio, speech-swift |
| Parakeet TDT 0.6B v3 | 0.6B | 6.95 | Chunked | 25 European | CC BY 4.0 | FluidAudio (Neural Engine), parakeet-mlx, mlx-audio, parakeet.cpp, whisper.cpp's `parakeet-cli` |
| Qwen3-ASR 0.6B | 0.6B | 7.07 | Chunked re-decoding | As 1.7B | Apache 2.0 | As 1.7B |
| Nemotron 3.5 ASR Streaming | 0.6B | Not on the card's table | **Yes**, 80 ms to 1.12 s chunks | 40 locales; Hindi (6.81 WER at 1.12 s), not Nepali | OpenMDW-1.1 | speech-swift (Core ML), FluidAudio, mlx-audio, parakeet.cpp |
| Moonshine v2 streaming | 34M, 123M, 245M | 12.01, 7.84, 6.65 | **Yes** | English and 9 others; not Hindi or Nepali | MIT | ONNX Runtime on the CPU |
| Whisper large-v3 | 1.55B | 8.24 | Chunked | 99, Nepali among them, poorly | MIT | whisper.cpp, WhisperKit, MLX |

Voxtral Mini 4B Realtime streams well (FLEURS 8.72% at a 480 ms delay) but needs about 8.4 GB of
weights, and Kyutai's 1B streaming model covers only English and French; neither fits a
16 to 32 GB computer that is also running an agent.

On streaming: for push-to-talk it is a nicety. Seeing words appear while you talk reassures, but
the text is only used when you let go, and the accuracy gap is real (Nemotron's English model
loses about a point and a half of WER going from 1.12 s to 80 ms chunks, *vendor*). Push-to-talk
with Nano first; live words are a second stage, in section [Live transcription](#live-transcription).

## Runtimes on a Mac

| Runtime | Language, licence | Backend | Transcribe 2 Nano? | Server |
|---|---|---|---|---|
| **FluidAudio** (FluidInference) | Swift, Apache 2.0 | Core ML on the Neural Engine | Yes, 2.0 and 2.0-nano | None; a CLI and a library |
| **speech-swift** (soniqo) | Swift, Apache 2.0 | MLX and Core ML | Cohere, version not stated | `speech-server`: OpenAI `/v1/audio/transcriptions` and a `/v1/realtime` WebSocket |
| **transcribe.cpp** (handy-computer, Handy's engine) | C++ on ggml, MIT | Metal, CPU | GGUF builds of 2.0 and 2.0-nano | Not found |
| **CrispASR** | C++ on ggml (a whisper.cpp fork), 54 speech-to-text backends | Metal, CPU | GGUF builds by `cstr` | `--server` |
| **mlx-audio** 0.6.10 | Python, MIT | MLX on the GPU | Yes | `mlx_audio.server`, OpenAI `/v1/audio/transcriptions` |
| parakeet.cpp | C++ on ggml, MIT | Metal, CPU | No (Parakeet, Nemotron) | `parakeet-server`, OpenAI shape, one request at a time, WAV only |
| whisper.cpp 1.9.6 | C++, MIT | Metal; Core ML encoder on the Neural Engine | No | `whisper-server` at `/inference`, not OpenAI's path |

Published speeds, all transcription only (not key release to text in place):

| What | Chip | Result | Source |
|---|---|---|---|
| Transcribe 2 Nano, Core ML 8-bit | M5 Pro | 23.7 s clip in 0.37 s (64x); encoder 41 ms per 35 s on the Neural Engine, 141 ms on the GPU | *vendor* |
| Parakeet TDT v3, FluidAudio | M4 Air | 0.10 s average for about 7 s clips | *third party* |
| Parakeet TDT v3, parakeet-mlx | M5, 16 GB | 172 ms median for about 9.5 s clips; peak memory 2.13 GB | *third party* |
| Qwen3-ASR 0.6B fp16 / 4-bit / 1.7B fp16, MLX | M4 Pro | 0.30 / 0.17 / 0.73 s for a 10 s clip; about 1.2 / – / 3.4 GB | *vendor* |
| Nemotron 3.5 streaming, Core ML INT8 | M5 Pro | 18.6 ms per 320 ms chunk at p50; peak RSS 1238 MB | *vendor* |
| superwhisper with Parakeet v3 | M4 / M4 Max | "0.07 s" / "0.06 s" | *vendor* |

One app's pull request measured 0.88 s for the step that pastes text into the focused app, more
than the transcription itself. Groundstop's page sets the text directly and has no such step.

## Languages

None of the small models handles Nepali well. The best small open results on FLEURS Nepali are
around a quarter of words wrong:

| Model | Nepali | Licence, runtime |
|---|---|---|
| IndicConformer 600M (AI4Bharat) | 23.7% WER | MIT, gated; ONNX; no Mac port found |
| Shravya 0.1 (120M) | 23.9% WER, 8.2% CER; "28 times faster than real time on 8 processor threads" | CC BY-NC (not commercial); ONNX |
| IndicConformer Nepali (120M) | 24.8% WER | ONNX |
| Meta MMS-1B | 33.6% WER | mlx-audio supports MMS |
| Qwen3-ASR-Nepali (1.7B fine-tune) | 37.0% WER | No Mac port named |
| Whisper large-v3 | 49.5% to 94% WER depending on who measured | Every Whisper runtime |
| Sarvam Saaras | Supports Nepali | Hosted API only |

Hindi is covered by Nemotron 3.5 streaming, Qwen3-ASR and Voxtral, not by Transcribe 2 or
Parakeet. So Groundstop's catalog should carry languages per speech model, the page should offer
dictation only in languages the configured model knows, and `language` should be set rather than
`auto` when it is known: Transcribe 2's card says auto-detection matches an explicit language
only on clips of 4 seconds or more, and most dictated requests are shorter.

## What it costs

**Memory.** On this computer, now (*measured*): the Splash model server's resident size is
12.5 GiB, the system has 40.6 GiB wired, each running sandbox's virtual machine process holds
3.5 to 3.6 GiB, 49% of memory is free and 550 MiB of swap is in use. A speech model is small beside
that:

| Speech model | On disk | In memory while loaded |
|---|---|---|
| Transcribe 2 Nano, Core ML 8-bit | 505 MB (*vendor*) | About 1 to 1.3 GB (*estimate*: Nemotron 3.5's 612 MB Core ML build peaks at 1238 MB) |
| Transcribe 2 Nano, BF16 | About 0.9 GB (*estimate*) | About 1.5 GB (*estimate*) |
| Transcribe 2 (2B), 8-bit | About 2 GB (*estimate*; the earlier 2B's Core ML INT8 encoder is 1.8 GB) | About 3 GB (*estimate*) |

On the 96 GB M2 Max either fits with room to spare. On the 16 to 32 GB computers SPEC 8.1 was
written for, where "a second model kept in memory takes about what one sandbox does", Nano is a
third of a sandbox and the 2B model nearly a whole one. So: Nano by default, the 2B model as a
choice for computers with 64 GB or more or for people who switch languages mid-sentence, and the
server stopped after `idle_unload` either way.

**Time.** For a 10-second request, scaling FluidAudio's M5 Pro number (64x real time) to an M2
Max whose Neural Engine is slower suggests 0.2 to 0.4 s after release (*estimate*). Loading costs
more: Core ML compiles a model for the Neural Engine on its first load and caches it, which can
take seconds; a warm reload from that cache is far quicker. Whether unloading after ten idle
minutes makes the first press after a break feel slow is a trial question.

**The agent's model.** On the Neural Engine, nothing: the GPU never sees the speech model. On
the GPU (mlx-audio, ggml with Metal), a 10-second request is a few hundred milliseconds of
compute (*estimate*), which costs a decoding agent a few dozen tokens, but it can also wait
behind a prefill batch of the agent's that takes a second or more. On the CPU (ggml), no GPU
contention either, at a few times the Neural Engine's latency (*estimate*).

**Energy.** Negligible next to an agent: a fraction of a second of Neural Engine work per
request.

## How it would fit Groundstop

Dictation is a feature of the page, not of a sandbox. The microphone is on the host, the audio
goes to a speech model on the host, and the text lands in the composer, where the user reads it
and sends it like anything typed. The guest never sees audio, and the gateway, the guest protocol
and the threat model's guest boundary do not change. What is new is a microphone in the page and
one more kind of local model server.

```mermaid
flowchart LR
  mic["microphone"] --> page["web app page<br/>AudioWorklet: 16 kHz mono"]
  page -- "POST /api/v1/dictation<br/>WAV, at most 2 min" --> web["web app"]
  web -- "Unix socket" --> daemon["daemon"]
  daemon -. "starts on first use,<br/>stops when idle" .-> stt["speech server<br/>(modelrunner)"]
  daemon -- "POST /v1/audio/transcriptions" --> stt
  daemon -- "text" --> page
  page --> composer["composer<br/>(user edits, then sends)"]
```

### The pieces

| Part | Change |
|---|---|
| `provider` | A second kind, `openai-transcription`: `POST /v1/audio/transcriptions` (multipart, OpenAI's shape), which speech-swift, mlx-audio and parakeet.cpp already answer. A local one carries `command` and `files` like a chat provider; a remote one must say `remote = true`, and the page must say the audio leaves the computer. |
| `modelrunner` | Nothing new: a speech server is a model server with a name, a command, a URL, a lock and a log. Downloads go through `download.go` as for chat models. |
| `modelcatalog` | An entry per speech model: languages, whether auto-detection is reliable on short clips, longest clip, size on disk and in memory, which modes it has (`clean`, `verbatim`). |
| `hostconfig` | A `[dictation]` table: `provider`, `language` (`auto` or a code), `mode` (`clean` or `verbatim`), `idle_unload` (default 10 minutes). |
| `daemon` | `POST /v1/dictation`: checks the body is WAV and at most two minutes, starts the speech server if it is stopped, forwards, answers `{text, seconds, ms}`. Stops a server it started for dictation after `idle_unload`, judged from the modification time of a `last-used` file in the server's folder, so the daemon still keeps nothing in memory. |
| `webapp` | Lets `/api/v1/dictation` carry up to 4 MiB (two minutes of 16 kHz 16-bit mono is 3.84 MB; today's limit is 2 MiB except for messages). Sends `Permissions-Policy: microphone=(self)`. The content policy needs no change: an AudioWorklet module from `'self'` is allowed by `script-src 'self'`, and `http://127.0.0.1` is a secure context, so `getUserMedia` works there. |
| page (`sandbox.js`) | A microphone button in the composer, and hold-to-talk on a key while the composer has focus. Records through an AudioWorklet, resamples to 16 kHz mono in the page, sends WAV on release, inserts the text at the caret, never sends the message by itself. The hint line says "Listening…" and then "Transcribing…". |

The web app's port is fixed (4781 by default), so the browser's microphone permission is granted
once and kept. A page reached on a port the system chose would ask again each time.

### Which server to run

The provider kind keeps the runtime swappable, which matters because every Transcribe 2 port is a
day old. The choice for the product:

- **macOS: a Neural Engine server.** Either speech-swift's `speech-server` as it is, or a small
  Swift program of Groundstop's own on FluidAudio that answers `/v1/audio/transcriptions` on
  loopback. The second is a few hundred lines, built by `make runtime` like the rest of the
  engine, and depends on one Apache-licensed library rather than a whole server.
- **Linux: ggml** (transcribe.cpp or CrispASR) on the CPU or the GPU, vendored the way llama.cpp
  is, once Groundstop runs there (its systemd unit exists; a Linux driver does not yet).
- **Not mlx-audio** in the product: it is the quickest way to try a model, but it brings Python.

### What the page can do and the operating system cannot

macOS dictation (press Fn twice) already works in the composer today, with no code, on the device
for many languages. Building dictation in is worth it only for what system dictation does not do:

- **One model, chosen and local**, the same on every computer, at the accuracy of the current
  leaderboard, and later the same on Linux, which has no system dictation to fall back on.
- **Words from the project.** Generic dictation mangles `groundstop`, `modelrunner` or
  `useEffect`, and Transcribe 2 takes no prompt or word list. The fix is a second pass: the
  sandbox's own model rewrites the transcript, given the names of files and symbols in the
  workspace. This follows SPEC 8.1's rule of asking the model the sandbox already uses rather
  than running another. It costs a short request (about 50 tokens out, under a second on Qwen4 at
  about 100 tokens a second) and should be optional, shown as a change the user can undo.

Global, every-app dictation (VoiceInk, Handy, FluidVoice, Superwhisper, Spokenly) is a different
product and not one Groundstop should become; people who want it already have good free ones,
several of which run Transcribe 2 since this week.

## Live transcription

Live transcription shows words while you speak: partial text that keeps being revised, then
final text for each phrase. It needs a model built to stream (one that commits to words from
the audio so far, with a fixed lookahead) or a fast model run again and again on the growing
recording, which costs more the longer you talk.

### The candidates

| Engine | How live | Accuracy | Languages | Size | Runs on a Mac with | Licence |
|---|---|---|---|---|---|---|
| **Apple SpeechTranscriber** (macOS 26) | Partials about once a second with `fastResults`, final text 0.15 s after speech ends (*measured*, below) | Not published by Apple; *third party* figures conflict (2.12% on clean English in one test, 14.0 against Whisper small's 12.8 in another) | 30 locales; `DictationTranscriber`, the same API with system dictation's model, 54 including Hindi; neither Nepali (*measured*, listed on this Mac) | Managed by the system; English was already installed | The Speech framework, from Swift | Part of macOS |
| **Nemotron 3.5 ASR Streaming** | Chunks from 80 ms to 1.12 s; Core ML INT8 takes 18.6 ms per 320 ms chunk at p50 on an M5 Pro (*vendor*) | Hindi 6.81 WER at 1.12 s | 40 locales, Hindi, not Nepali | 0.6B; 612 MB Core ML, peak 1238 MB | speech-swift, FluidAudio, mlx-audio, parakeet.cpp, CrispASR | OpenMDW-1.1 |
| Nemotron Speech Streaming en | Chunks from 80 ms to 1.12 s; FluidAudio 42x real time at 560 ms on an M5 Pro (*vendor*) | 8.43% WER at 80 ms to 6.93% at 1.12 s (Nano offline: 5.77) | English | 0.6B | FluidAudio, speech-swift, mlx-audio | NVIDIA Open Model License |
| Parakeet Realtime EOU | 160 or 320 ms chunks, and it marks the end of an utterance (p50 160 ms) | 9.30% WER at 160 ms; no punctuation or capitals | English | 120M | FluidAudio, speech-swift, parakeet.cpp | NVIDIA Open Model License |
| Moonshine v2 streaming | Response 50, 148 and 258 ms for tiny, small and medium on an M3 (*vendor*) | 12.01, 7.84, 6.65% | English and 9 others | 34M, 123M, 245M | ONNX Runtime on the CPU | MIT |
| Kyutai STT 1B | 0.5 s fixed delay, with voice-activity detection built in | Not found for the Mac | English, French | 1B | speech-swift, CrispASR; moshi-mlx names only the 2.6B model | CC BY 4.0 |
| Voxtral Mini 4B Realtime | Delay from 80 ms to 2.4 s, 480 ms recommended; voxtral.c runs about 2.5x real time on an M3 Max (*vendor*) | FLEURS 8.72% at 480 ms (5.90 offline) | 13, Hindi among them | 4B, about 8.4 GB of weights | voxtral.c, mlx-audio | Apache 2.0 |
| Confucius4-R2T2 (NetEase Youdao, November 2026) | Chunks from 80 ms to 2 s | 5.76% at 160 ms (*vendor*) | Chinese, English | 1.7B (from Qwen3-ASR) | Not found; ships a WebSocket server | Not checked |

Transcribe 2 is not on the list: it has no streaming, and running it again on the growing
recording every second would cost a 60-second dictation about 30 full passes.

### Apple's engine, timed on this computer

A 14.25-second English request, spoken by the `say` voice Samantha and fed to `SpeechTranscriber`
(en-US) in 100 ms buffers at the pace of speech. M2 Max, macOS 26, on battery, Splash loaded but
idle, two sandboxes running. One synthetic clip, so the timings are indicative and the accuracy
flattering.

| Options | Partial text | Final text |
|---|---|---|
| `volatileResults` | In bursts about every 4 s; each burst reached to within 0.15 to 0.5 s of the audio fed | Each sentence 3.7 to 4.3 s after it ended; the last 0.16 s after the audio ended |
| `volatileResults` + `fastResults` | About once a second, reaching to within 0.6 s of the audio fed | Each sentence 0.7 to 1.4 s after it ended; the last 0.15 s after the audio ended |

Preparing the analyzer took 0.04 s with the English model installed. The probe's own resident
memory peaked at 21 MB: recognition runs in Apple's `localspeechrecognition` service, whose memory
for the model this measurement cannot see. The final text was right word for word, with numbers
written as digits ("2nd provider kind", "10 idle minutes"), and "first use" written "1st use" in
one of the two runs.

### How live would fit Groundstop

**Carry it as chunks up and events down, without WebSockets.** The page posts the audio of the
last 250 to 500 ms to `/api/v1/dictation/<id>/audio` as it records, and reads partial and final
text from `GET /api/v1/dictation/<id>/events`, an event stream like a sandbox's. The web app's
proxy already passes event streams through as they arrive (`FlushInterval: -1`), a request
carrying a few hundred milliseconds of audio costs about a millisecond on loopback, and Go's
standard library has no WebSocket server, so this adds no dependency to the one Groundstop has. Streaming a single request body
from the page would need HTTP/2, which the loopback web app does not speak.

**Show live text, then let the accurate model have the last word.** Two passes:

1. While you speak, a streaming engine shows partial text in the composer, marked as provisional.
2. When you let go, Transcribe 2 Nano transcribes the whole recording, which the page kept, and
   its text replaces the preview, a fraction of a second later.

The streaming model only has to be fast; Nano decides what is sent. The cost is two models while
dictating. On macOS the first pass can be Apple's `SpeechTranscriber`, which costs Groundstop no
memory or download for English and was measured above. Elsewhere, and for Hindi, Nemotron 3.5
ASR Streaming through a ggml runtime or Core ML.

**Or one pass, if Apple's final text is good enough.** On this clip the final text came 0.15 s
after speech ended and was correct. If that holds on real voices dictating coding requests, Apple's
engine alone gives live text on macOS with no model to load, and Nano becomes the choice for
Linux, for the 14 languages Apple's list lacks, and for people who want the same model everywhere.

**Hands-free is a later question.** An end-of-utterance signal (Parakeet Realtime EOU, Kyutai's
built-in detection) could end a recording without a key. It should never send the message by
itself.

## A trial before any code

On mains power, High Power mode, nothing else running except what the step asks for:

1. **Latency, idle.** Transcribe 2 Nano through FluidAudio's CLI (Neural Engine), through
   transcribe.cpp or CrispASR (Metal, then CPU), and through mlx-audio (GPU), on recorded clips of
   3, 10, 30 and 90 seconds. Time from the end of the audio to text, cold load, warm load, peak
   resident memory.
2. **Latency while an agent works.** The same clips while Qwen4 on Splash is (a) decoding and
   (b) in a long prefill. This is the number that picks the backend.
3. **The agent's loss.** Qwen4's decode tokens per second with and without a dictation request
   every 10 seconds, per backend.
4. **The 2B model**, steps 1 and 2 on the best backend, and its WER on a few minutes of the
   user's own dictated coding requests against Nano's.
5. **Nepali**, a short check of IndicConformer 600M on the CPU through ONNX Runtime, to know how
   far off it is.
6. **Live**, Apple's `SpeechTranscriber` with `fastResults` and Nemotron 3.5 streaming through
   FluidAudio, on real recorded voices: how far partial text trails speech, how often it is
   revised, and the word error of each one's final text against Nano's on the same recording.

Downloads: about 0.5 GB for Nano's Core ML build, about 0.5 to 0.9 GB for a GGUF build, 2 to
4 GB if the 2B model is tried, plus FluidAudio and one ggml runtime built from source.

## Sources

- Cohere: [Transcribe 2 blog](https://cohere.com/blog/transcribe-2), [2B model card](https://huggingface.co/CohereLabs/cohere-transcribe-2.0), [Nano model card](https://huggingface.co/CohereLabs/cohere-transcribe-2.0-nano), [changelog](https://docs.cohere.com/changelog/transcribe-2), [ports on Hugging Face](https://huggingface.co/models?search=cohere-transcribe-2.0)
- Runtimes: [FluidAudio](https://github.com/FluidInference/FluidAudio) and its [benchmarks](https://github.com/FluidInference/FluidAudio/blob/main/Documentation/Benchmarks.md), [Nano Core ML build](https://huggingface.co/FluidInference/cohere-transcribe-2.0-nano-coreml), [speech-swift](https://github.com/soniqo/speech-swift), [transcribe.cpp](https://github.com/handy-computer/transcribe.cpp), [CrispASR](https://github.com/CrispStrobe/CrispASR), [mlx-audio](https://github.com/Blaizzy/mlx-audio), [parakeet-mlx](https://pypi.org/project/parakeet-mlx/), [parakeet.cpp](https://github.com/mudler/parakeet.cpp), [whisper.cpp](https://github.com/ggml-org/whisper.cpp), [mlx-qwen3-asr](https://github.com/moona3k/mlx-qwen3-asr/), [voxtral.c](https://github.com/antirez/voxtral.c)
- Streaming models: [Nemotron 3.5 ASR streaming](https://huggingface.co/nvidia/nemotron-3.5-asr-streaming-0.6b), [its Core ML INT8 build](https://huggingface.co/aufklarer/Nemotron-3.5-ASR-Streaming-0.6B-CoreML-INT8), [Nemotron streaming en](https://huggingface.co/nvidia/nemotron-speech-streaming-en-0.6b), [Moonshine v2 paper](https://arxiv.org/html/2602.12241v1), [Kyutai delayed streams](https://github.com/kyutai-labs/delayed-streams-modeling), [Voxtral Mini 4B Realtime](https://huggingface.co/mistralai/Voxtral-Mini-4B-Realtime-2602)
- Apps and third-party timings: [VoiceInk](https://github.com/Beingpax/VoiceInk), [Handy](https://github.com/cjpais/Handy), [FluidVoice](https://github.com/altic-dev/FluidVoice), [Spokenly on Parakeet](https://spokenly.app/blog/parakeet-models), [superwhisper benchmark](https://superwhisper.com/benchmarks/parakeet-v3), [Whisper vs Parakeet on a Mac](https://clemii.com/blog/whisper-vs-parakeet-mac), [benchmark on an M4 Air](https://dev.to/konrad_sierzputowski_c86a/how-i-benchmarked-on-device-speech-to-text-on-apple-silicon-whisper-vs-parakeet-dne), [paste latency PR](https://github.com/dtacci/superduper/pull/14)
- Nepali: [Qwen3-ASR-Nepali](https://huggingface.co/sidskarki/Qwen3-ASR-Nepali), [BuzzASR](https://huggingface.co/BuzzASR/nepali), [Shravya](https://huggingface.co/fiste-ai/shravya)
- Apple's own engine: [WWDC25 session 277](https://developer.apple.com/videos/play/wwdc2025/277/), [SpeechTranscriber](https://developer.apple.com/documentation/speech/speechtranscriber), [DictationTranscriber](https://developer.apple.com/documentation/speech/dictationtranscriber), [Argmax on SpeechAnalyzer](https://www.argmaxinc.com/blog/apple-and-argmax), [Inscribe's benchmark via Gigazine](https://www.gigazine.net/gsc_news/en/20260714-apple-speech-analyzer-benchmark/)
- Newer streaming models: [Confucius4-R2T2](https://github.com/netease-youdao/Confucius4-R2T2), [its paper](https://arxiv.org/html/2611.06043)
