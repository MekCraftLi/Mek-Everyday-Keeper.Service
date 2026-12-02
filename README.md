# Mek-Everyday-Keeper Service

Lightweight Go data hub, query engine, and archive manager for Everyday Keeper.

## Target Capabilities
- Unified REST API (`/api/v1`) for ingestion, control, aggregation queries, multimodal journal, and annotations
- SQLite (WAL) storage + Content-Addressable Asset Store (CAS `sha256` deduplication)
- Tiered lossless/high-efficiency compression (`zstd`, `cjxl`, `AV1`, `Opus`) with `archive_uri` pointer restoration
- `keeper` CLI & optional MCP adapter

## Build & Run (Linux)
```bash
go build ./cmd/keeper-server
```
