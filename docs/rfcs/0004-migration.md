# RFC 0004: moving existing fragments onto stack-fragments

- **Status:** decided 2026-12-28

## Problem

Fragments already exist: the plugin registry resolves and publishes them, kind-fragments publishes
compose-template fragments and a source plugin that renders them, and kind-compose runs that plugin
through its `source` plugin kind. Their users must keep working while everything moves.

## Decision

1. **plugin-registry** marks its fragment API deprecated (`Deprecated:` on the Go API, and a warning
   from `publish fragment` pointing here). That is a minor release, not a break. Removal is a later
   release, after its users have moved.
2. **kind-fragments** becomes the content repository: its fragments are added in this format beside
   the old ones and published with `stack-fragments publish`. The old fragments, the source plugin
   and its `pack` stay published, deprecated. An optional feature of an old fragment becomes a
   fragment of its own.
3. **kind-compose** gains `use:`, resolved through the resolver plugin, the overlays mapped to
   compose and merged with the project's own compose files. `fragments:` keeps working with a
   deprecation warning.
4. **The `source` plugin kind retires** in the first kind-compose release after the new-format
   fragments are published and one release has carried the warning.
