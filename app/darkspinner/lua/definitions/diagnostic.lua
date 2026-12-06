---@meta

---Sequential local evidence, never an atomic or paused game dump. Capture uses
---the client timeout with a 10-second cap; partial artifacts survive failure.
---@class ClientDiagnostics
---@field Capture fun(self:ClientDiagnostics,label:string):DiagnosticCapture|nil,ScenarioError|nil Saves a manifest, owned-window screenshot and bounded complete log records. Use Must only when all observations are required.
---@field WaitForSignal fun(self:ClientDiagnostics,name:string,timeout_ms?:integer):ObserverSignalReceipt|nil,ScenarioError|nil Waits for signal-<name>.json in this launch's signal_directory. Requires schema=1, matching name, pid and instance_id; the external observer owns the claim. The client must remain alive. Performs no gameplay action or capture.

---@class ObserverSignalReceipt
---@field client_id string
---@field signal {schema:integer,name:string,pid:integer,instance_id:string}
---@field path string
---@field observed_at string

---@class DiagnosticCapture
---@field schema integer
---@field label string
---@field is_complete boolean False if any required observation, file or identity recheck failed.
---@field is_atomic false Independent samples can span game progression; no pause is implied.
---@field started_at string
---@field finished_at string
---@field manifest_path string Empty if persistence failed before a manifest could be saved.
---@field client ClientSnapshot Original owned process snapshot, including launch mode.
---@field profile ProfileSnapshot|nil Unavailable for a stopped process to avoid attributing a reset alias's new account.
---@field world WorldSnapshot|nil Bounded scalar server observation; availability is explicit outside committed gameplay.
---@field window WindowCommandResult|nil Fresh Fang window receipt, when available.
---@field screenshot DiagnosticScreenshot|nil Saved through the existing owned-window capture path.
---@field traces DiagnosticTrace[] Bounded copies, not references to moving logs.
---@field snapshot DiagnosticSnapshot|nil Gameplay captures additionally retain the existing full raw server/native snapshot and bounded RakNet ring. Unavailable before active gameplay. Partial failures retain artifact paths and make is_complete false; collection does not pause simulation or prove parity.
---@field failures table<string,DiagnosticFailure> JSON failure snapshots; the returned error exposes typed ScenarioError.Failures separately.

---@class DiagnosticFailure
---@field code? string
---@field context? string
---@field message string
---@field client_instance_id? string
---@field action_id? string
---@field cause? DiagnosticFailure
---@field failures? table<string,DiagnosticFailure>

---@class DiagnosticSnapshot
---@field request string Exact native snapshot request, never nearest-time correlation.
---@field is_complete boolean Requires exact native boundary, bound server gameplay identity and revalidated owned process/login.
---@field is_atomic false Server, native and protocol observations are sequential.
---@field started_at string
---@field finished_at string
---@field state_captured_at string Authoritative server model sample time; distinct from native request/response and packet emission timestamps.
---@field artifacts DiagnosticArtifact[] Immutable allowlisted paths under this run's report or protocol trace tree; inspect capture-metadata for per-source statuses and recorder loss.

---@class DiagnosticArtifact
---@field role string server-state, client-memory, client, capture-metadata or raknet.
---@field path string
---@field size integer|nil
---@field sha256 string

---@class DiagnosticScreenshot
---@field client_id string
---@field instance_id string
---@field process_id integer
---@field is_available boolean
---@field is_complete boolean
---@field image_path? string
---@field metadata_path? string
---@field image_sha256? string

---@class DiagnosticTrace
---@field name string Client, server protocol or server log.
---@field path string Empty if that copy failed.
---@field sha256 string SHA256 of the saved bytes, empty on failure.
---@field source_size integer Source length sampled before reading.
---@field source_offset integer Offset of the first saved complete record.
---@field size integer Saved bytes; at most 512 KiB per source.
---@field is_truncated boolean Source bytes were omitted before or after the copy.
---@field started_at string
---@field finished_at string
