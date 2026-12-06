package migration

// Source business selector contract, revision ef9839797833729c62b7e01eadba1ae323ec03dd.
//
// This file records provider-owned interpretations used by source_business*.go.
// It is deliberately not a new registry, manager, task queue, or file importer.
// The sourcebusiness.Reader public Core port owns file evidence/FD/snapshot
// mechanics; Video alone validates the original 12 ledger entries, exact table
// columns/FKs, integrity and private owner/project/reference semantics.
//
// Finite table/JSON classification (all 13 original business tables):
//
// video_editor_projects: id/owner define the Video project scope. Source project
// provenance is an external project reference, not an asset. Title/status/time/
// revision/compiler strings carry no asset selection semantics.
//
// video_editor_timelines.document: tracks[].clips[].assetId/fontAssetId and
// assetOrganization.rootAssetIds/folders[].assetIds. Includes muted/hidden clips.
// Source: editor/snapshot_queries.py:timeline_asset_ids and
// editor/snapshot_format.py:remap_timeline.
//
// video_editor_operation_batches.operations: addTrack.track.clips, addClip.clip,
// restoreClipStates.clips, setAssetOrganization.organization, updateClip's
// fontAssetId only. Source explicitly ignores updateClip.patch.assetId and
// updateTrack.patch.clips. apply/undoClipMerge.taskId refers to a Video task,
// whose source snapshot/sourceAssets/output are separately retained. Other
// Source operation variants change graph/time/effects, not original IDs.
// Source: editor/schemas/timeline.py, editor/schemas/clip_merge.py,
// editor/rules/timeline_operations.py and storage/migration_records.py legacy
// addTransition contract. Unknown variants remain unresolved, never executed.
//
// video_editor_asset_metadata: asset_id and project_id define current metadata;
// probe/default_effects are descriptive typed JSON. proxy/thumbnail/waveform
// filenames are private derivative locators, never original IDs or paths to
// open. Source: editor/storage/models.py, schemas/base.py,
// editor/migration_artifacts.py. Their actual bytes remain external.
//
// video_editor_tasks: output_asset_id plus all snapshot_document timeline slots.
// All statuses/cancel_requested/retired records survive. media/asset_bake input
// request_payload.assetId, bake result_detail.sourceAssetId; clip_merge's
// result_detail.source.clips/neighbors and sourceAssets[][0]; segment_export
// result_detail.segments/results[].assetId and targetProjectId. Completed
// handoff results refer to Visual, queued segment inputs still refer to Video.
// request_payload.target.projectId differs from frozen.target.project_id.
// render/preview_render probe/preset/fingerprint/retired fields add no assets.
// Source outputFilename is an Assets original label (render_delivery.py and
// handoffs/segment_results.py), not proof of a derived file at that name.
// Source: media_registration.py, media_variants.py, baking/bake_requests.py,
// clip_merging/{tasks,document,context}.py, handoffs/segment_{requests,results}.py,
// render_requests.py, preview_renders.py and schemas/base.py:VideoEditorTaskOut.
// Older VideoTaskRecord's five-kind enum is not used to discard preview_render.
//
// video_render_dispatches.frozen: exact media originals in files[].id, timeline
// document, segments[].asset_id; image_bake is chroma configuration. target is
// an external Visual project. task_id is a Rendering export-job ID. All three
// Source work variants are classified; unknown variants/fields are unresolved.
// Source: contracts/video_editor/video_exports.py, baking/bake_requests.py.
// render_delivery.py:settle clears a terminal dispatch to {} (or {preview:true}
// for preview retirement). Only settled=true plus a terminal matching task
// permits this known tombstone; a missing task remains archived receipt history.
//
// video_media_dispatches: asset_id and external Rendering media task_id.
// historical=true can legitimately lack a Video task (migration_records.py
// creates deterministic media job IDs); no missing task is invented or run.
//
// video_asset_intakes: id denotes an external Assets write receipt. target_path
// is a service HTTP route, assertion a private capability; neither is a local
// path or asset ID. expected_count/state/time are metadata. Actual retained
// originals require the Assets receipt closure. Source: editor/asset_intake.py.
//
// video_motion_handoffs: payload.remote_id is a Rendering transfer ID;
// output_asset_id is an original. output_descriptor is MIME/filename/hash/size
// metadata, source_path is an HTTP route. Source: editor/motion_media.py and
// contracts/video_editor/video_handoff.py. No transfer/sidefile is fetched.
//
// video_import_batches.result: SnapshotImportResult.project.id establishes the
// scoped (possibly deleted or not-yet-published) Video project; asset_ids and
// document are selected, sourceProjectId/sourceApplication are external
// provenance. SHA/manifests/handoff_archive_sha256 identify external archives,
// not assets. Source: editor/snapshot_imports.py and storage/galgame_handoff_records.py.
//
// video_reference_mutations.change: explicit asset_ids/metadata_asset_ids/
// carried_asset_ids; project changes bind resource_id as a Video project.
// file-name/file-removal bind the provider extension's project_id and select
// resource_id as an original. video_file_removal.render_id references Assets
// VideoFileWriteReceipt (UUID.hex in Source), NOT Rendering. asset_intent_id
// is a private Assets intent; delivered_result holds commit/abort revision
// state, no new original. authority is opaque and never yielded. Unrecognized
// extensions or history/export scopes lacking project evidence block closure.
// Source: editor/{project_layouts,media_edits}.py,
// media/video/video_file_changes.py, media/clients/{reference_records,reference_mutations}.py,
// contracts/asset_library/references.py.
//
// video_segment_deliveries: external Visual/Assets handoff keyed by task_id;
// scope digest/state/error have no standalone original IDs. A pending record
// is a retained fact, not permission to replay its job.
//
// video_migration_receipts.receipt: original BatchReceipt run/owner/batch/dataset/
// checksum/count metadata. It has no asset execution semantics. Unknown tables
// remain global archive counts only; their private rows are never yielded into
// an individual owner's plan or claimed readable by the new application.
//
// Result semantics:
//  - yields are private/provisional until the entire Reader call succeeds;
//  - SHA256 hashes ordered facts including owner/project/field/kind/history;
//    counts are fact occurrences, not distinct assets or copied originals;
//  - DatabaseReferencesComplete covers only this finite known business schema;
//  - SourceAttested additionally binds the approved manifest and exact DB bytes;
//  - BundleComplete remains false: identity, all Assets historical pins/links,
//    Rendering receipts/sidefiles, cross-app handoffs, archives and final account
//    publication must be reconciled by their providers. No task is reactivated.
//
// Bounds: 2 GiB source DB (private disk copy in Core), 16 MiB per SQL cell,
// 32 MiB per selected row, 200,000 JSON nodes and nesting depth 64, 100,000 entries
// per small identity index, 1,000,000 total rows and 1,024 tables. Exceeding any
// limit rejects rather than truncates. No original media is opened or copied.
//
// Verification: real synthetic 12-ledger SQLite + actual public Core Reader;
// owner isolation, all six task kinds/13 tables, unknown archive, late failure,
// SHA/manifest/path/WAL/cancel, schema/FK/JSON negatives, concurrent reads; pinned
// pure Source AST functions validate 20 timeline/remap and two actual segment
// settlement vectors. This is not real-source staging or full HTTP/DTO coverage.
