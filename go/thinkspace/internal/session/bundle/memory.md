
# ThinkSpace Memory, Context Horizons & Intention Routing (`memory.md`)

ThinkSpace treats LLM context not as a flat chat transcript, but as a **cache-partitioned, intention-driven cognitive bundle**. Every turn pairs a **semantic intention** (who handles the turn and at what reasoning depth) with a **bundle strategy** (how much spatial, temporal, and recalled memory is assembled), while logging the exact inputs and cache metrics to a content-addressed `ContextRecipe` ledger.

---

## 1. The Two Memory Horizons (How Raw History Compresses Into Digests)

Long conversations are bounded by two persistent UUID watermarks on `ChatMeta`, managed by `SessionDigestor` after main-track turns (off-record `aside-*` and ephemeral `flow-*` / `epic-*` subgraphs do not advance main horizons):

1. **`DigestionHorizon` (The Raw Working-Memory Cutoff):**
   - Marks the newest event already compressed into durable `DigestMeta` chapters.
   - During bundle assembly, `gatherTimelineFrom` walks backward from the live tail and stops once it hits `DigestionHorizon` (unless an older turn was explicitly marked `pinned_context: "true"` by the user).
2. **`EvaluationHorizon` (The Anti-Thrash Watermark):**
   - Tracks the tail event at the last digestion check. Once volatile events exceed `trigger_threshold`, background digestion waits for at least **4 new substantive events** (~2 user/model turn pairs) past `EvaluationHorizon` before firing again.

### Default Horizon Thresholds (`thinkstate.MemoryConfig`)
Unless overridden in a ThinkState YAML:
- **`trigger_threshold: 12` events (~6 turns):** Background digestion becomes eligible once 12 raw post-horizon events accumulate.
- **`max_volatile: 20` events (~10 turns):** Hard ceiling that forces background compression immediately.
- **`active_buffer: 6` events (~3 turns):** When digestion fires, the newest 6 events stay untouched as raw `WorkingMemory`, while everything older (`volatile[:len-6]`) is distilled by `memory_distiller` (`gemini-4-neon · low`) into tagged Markdown digests and `DigestionHorizon` advances to the split boundary.
- **`focus_depth: 3` tagged nodes (`2` in `golang.yaml`):** Controls how many recent tagged events define `PrimaryFocus` before older tags roll into `RelatedContext`.

*(Planned "3rd Memory Level" / Domain Charter):* A concise (~150–300 token) session charter summarizing the overarching domain or project goal sits naturally inside `StableMemory`, updating only at `DigestionHorizon` epoch boundaries so global worldview stays anchored without per-turn cache churn.

---

## 2. Prefix-Cache Partitioning (Why Tags & Recalls Don't Break the Cache)

Provider implicit prefix caches act like a radix tree (trie) keyed from token 0. Any mutation near the top of a prompt invalidates cached tokens downstream. ThinkSpace partitions `Trajectory` by **mutation frequency**:

```text
┌─────────────────────────────────────────────────────────────────────────┐
│ STABLE CACHED PREFIX (Anchored from Token 0)                            │
│  1. SystemInstruction: Strategy Preamble (if short) + Role Persona      │
│  2. Workspace Mapbook: None (short) | Compact (medium) | Full AST (long)│
│  3. StableMemory: Sticky Digests (`is_sticky: true`) + Global Untagged  │
│     SpaceContexts (+ future Domain Overview / Charter)                  │
│  4. WorkingMemory: Post-DigestionHorizon raw turns (append-only in long)│
├─────────────────────────────────────────────────────────────────────────┤
│ VOLATILE TAIL ENVELOPE (Appended inside final Catalyst turn)            │
│  5. RecalledMemory: `[CONTEXT HORIZON METADATA]` (active & dormant tags │
│     available via `query_lens`) + Tag-Matched Non-Sticky Digests        │
│  6. Workbench: `!f` / `!w` sources, target files, & tag-enriched files  │
│  7. Catalyst: The user's current prompt + any in-turn tool exchanges    │
└─────────────────────────────────────────────────────────────────────────┘

```

* **Focus shifts are cache-safe:** When conversation tags shift (e.g., `#auth` → `#storage`), newly recalled digests and `[CONTEXT HORIZON METADATA]` swap at the **tail** (`RecalledMemory` + `Workbench`), leaving `SystemInstruction + Mapbook + StableMemory + WorkingMemory` intact in the prefix cache.
* **Prefix-safe `short` detours:** When a turn uses `short` (`quick_exchange` or `/aside`), `BundleAssembler` prepends `[FAST LOW-CONTEXT EXCHANGE]` at **token 0** of `Rules.Persona`. Rather than overwriting a warm `medium` or `long` cache, this forks onto a tiny parallel branch in the provider's radix tree while explicitly instructing the model not to guess unseen file paths.

---

## 3. What a "Normal" Context Contains (`short` vs `medium` vs `long`)

Defined centrally under `bundle_strategies` in `models.yaml`:

| Dimension | `short` (`quick_exchange` / `/aside`) | `medium` (**Normal `chat` default**) | `long` (**`architect` / `manager` default**) |
| --- | --- | --- | --- |
| **Token-0 Preamble** | `[FAST LOW-CONTEXT EXCHANGE]` | None | None |
| **Workspace Mapbook** | `none` (0 tokens; skips FS walk) | `compact` (file tree + package/doc titles; omits AST signatures) | `full` (exported Go struct/interface/func contracts & internal import DAG, or full doc overviews + tag index) |
| **Raw Working Turns** | **Last 2 turns** (up to 4 events; `max_volatile_events: 6`) | **Last 4 turns** (up to 8 events; `max_volatile_events: 10`) | **All post-horizon turns** (typically **3–10 turns** / 6–20 events between digestion epochs; hard cap 50 events) |
| **Sticky / Global (`StableMemory`)** | All sticky digests & global `SpaceContext`s | All sticky digests & global `SpaceContext`s | All sticky digests & global `SpaceContext`s |
| **Tag-Recalled Digests (`RecalledMemory`)** | **Max 1** newest primary-tag digest (`strict_turn`; no recent fallback buffer if focused) | **Max 3** newest primary + related digests (`tail_recalled`; up to 3 recent fallback digests) | **All matching** primary + related + untagged digests + 3-digest recent continuity buffer (`epoch_latched`) |
| **Auto `EnrichBundle`** | `false` | `false` | `true` (e.g., `#dependencies` auto-injects `go.mod` / `go.work`) |

**In short, a "normal" everyday conversational turn (`simple_chat` → `medium`) contains:**

* The compact directory/package Mapbook (so the model knows real file paths without paying for every AST signature),
* All sticky project invariants in `StableMemory`,
* Up to **4 raw recent turn pairs** (8 messages),
* Up to **3 tag-relevant historical digests** + dormant tag pointers (`query_lens`) at the tail.

---

## 4. Intentions & `TurnRouter`: Aligning Focus, Cache, and Cost

Instead of juggling independent `Model × Thinking × Strategy` knobs, `models.yaml` layers **Engines → Intentions → Roles**:

1. **`available_models` (Engines):**
* `fast` → `gemini-4-helium` (high-speed generation, synthesis, adversarial tests)
* `chat` → `gemini-4-neon` (balanced conversational ideation & distillation)
* `deep` → `gemini-4-carbon` (deep architectural reasoning, DAG planning & wave review)


2. **`intentions` (Cognitive Stances):**
* `quick_exchange`: `chat` (`neon`) · `thinking: low` · `short`
* `simple_chat`: `chat` (`neon`) · `thinking: low` · `medium`
* `architect`: `deep` (`carbon`) · `thinking: high` · `long`
* *(Workflow intentions: `code_planning` / `wave_review` on `deep · high`; `code_generation` on `fast · medium`; `synthesis` / `adversarial_test` on `fast · high`; `memory_distillation` on `chat · low`.)*



### How `TurnRouter` Combines With Memory on Each Turn

When the user leaves the composer in `Auto` (explicit Send Options drawer overrides and `/slash` commands bypass routing and log `router_mode: "manual"`):

1. **Preventing Cost & Overthinking (`neon · low` Triage Cascade):**
* Entry turns start on `chat` (`gemini-4-neon · low`) rather than burning `gemini-4-carbon · high` + a full AST Mapbook on exploratory questions.
* `chat` can still inspect specific files on demand via `inspect_workspace` (using a read-only `scout` sub-call off the main timeline) or recall older chapters via `query_lens`, and only escalates to `architect` (`carbon · high · long`) when the user actually asks for a codebase audit, multi-step plan, or file mutation.
* *(Direct heuristic jumps to `architect` in `DeterministicRouter` are kept disabled by default so question-framed prompts containing words like "refactor" don't false-trigger `carbon · high`.)*


2. **Reducing Noise & Sharpening Focus (`quick_exchange` on Cold Standalone Prompts):**
* When the prefix cache is cold (or already `short`) and the prompt is a concise, self-contained question with no `!f` files or workspace path references, `DeterministicRouter` selects `quick_exchange` (`short`).
* Stripping the Mapbook and capping recalls to 1 digest keeps small questions fast, cheap, and focused without distracting the model with unrelated repository structure.


3. **Protecting Warm Caches (`WarmPrefixHint` Hysteresis):**
* Once a conversation is actively grounded in `simple_chat` (`medium`) or `architect` (`long`), a brief follow-up within the warm-cache TTL (~4 minutes) like *"what about nil slices there?"* is held on `simple_chat` (`cache_affinity_hit: true`) rather than dropping to `quick_exchange`.
* That preserves conversational continuity (the follow-up almost always refers to the active workspace thread) and reuses the already-paid prefix cache instead of oscillating Mapbook tiers.


4. **Full Glass-Box Auditability:**
* Every turn stamps `intention`, `context_strategy`, `router_mode`, `routing_reason`, `cache_affinity_hit`, and provider-reported `cached_tokens` / `thoughts_tokens` onto its `ContextRecipe`, so you can inspect and compare deterministic vs. future LLM-triage routing directly in the Recipe Inspector.
