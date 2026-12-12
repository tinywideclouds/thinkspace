# llm-ui-timeline

Pure presentational UI components for chat timelines, scroll physics, turn grouping, TOC drawers, and message/delta/aside/track-fork blocks.

## Components
* **Viewport & Layout:** `ScrollViewportComponent`, `TurnGroupComponent`, `DigestTocDrawerComponent`, `ActionBarComponent`, `TimelineSettingsMenuComponent`, `TagRibbonComponent`, `InlineEditComposerComponent`.
* **Timeline Blocks:** `BlockRouterComponent`, `UserMessageBlockComponent`, `ModelMessageBlockComponent`, `FileDeltaBlockComponent`, `SystemWhisperBlockComponent`, `TimelineGapBlockComponent`, `TrackForkBlockComponent`, `AsideTrackBlockComponent`, `SkeletonBlockComponent`.

## Rules
* **MUST** remain 100% presentational (`input()` / `output()` only).
* **MUST NOT** inject or import `@org/llm-state-*`, `@org/llm-data-access-*`, `@org/llm-facade-*`, or `@org/llm-core-protos`.
* **MUST** import domain contracts exclusively from `@org/llm-domain-*`.