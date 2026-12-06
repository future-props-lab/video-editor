package migration

import "encoding/json"

func readSourceValue(d *json.Decoder, depth int, budget *int) (any, error) {
	*budget--
	if *budget < 0 {
		return nil, ErrSourceBusiness
	}
	if depth > 64 {
		return nil, ErrSourceBusiness
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, ErrSourceBusiness
			}
			if _, ok = m[key]; ok {
				return nil, ErrSourceBusiness
			}
			v, e := readSourceValue(d, depth+1, budget)
			if e != nil {
				return nil, e
			}
			m[key] = v
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := readSourceValue(d, depth+1, budget)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	case json.Delim(']'), json.Delim('}'):
		return nil, ErrSourceBusiness
	default:
		return t, nil
	}
}
func (s *sourceSelector) clip(v any, path string) error {
	m, e := object(v)
	if e != nil {
		return e
	}
	for _, k := range []string{"assetId", "fontAssetId"} {
		if e = s.asset(m[k], path+"."+k); e != nil {
			return e
		}
	}
	return nil
}
func (s *sourceSelector) clips(v any, path string) error {
	a, e := array(v)
	if e != nil {
		return e
	}
	for _, v := range a {
		if e = s.clip(v, path+"[]"); e != nil {
			return e
		}
	}
	return nil
}
func (s *sourceSelector) ids(v any, path string) error {
	a, e := array(v)
	if e != nil {
		return e
	}
	for _, v := range a {
		if e = s.asset(v, path+"[]"); e != nil {
			return e
		}
	}
	return nil
}
func (s *sourceSelector) organization(v any, path string) error {
	m, e := object(v)
	if e != nil {
		return e
	}
	if e = s.ids(m["rootAssetIds"], path+".rootAssetIds"); e != nil {
		return e
	}
	a, e := array(m["folders"])
	if e != nil {
		return e
	}
	for _, v := range a {
		f, e := object(v)
		if e != nil {
			return e
		}
		if e = s.ids(f["assetIds"], path+".folders[].assetIds"); e != nil {
			return e
		}
	}
	return nil
}

// snapshot_queries.timeline_asset_ids / snapshot_format.remap_timeline own
// these exact slots. Hidden, muted and non-current history are not filters.
func (s *sourceSelector) timeline(v any, path string) error {
	m, e := object(v)
	if e != nil {
		return e
	}
	a, e := array(m["tracks"])
	if e != nil {
		return e
	}
	for _, v := range a {
		track, e := object(v)
		if e != nil {
			return e
		}
		if e = s.clips(track["clips"], path+".tracks[].clips"); e != nil {
			return e
		}
	}
	return s.organization(m["assetOrganization"], path+".assetOrganization")
}
func (s *sourceSelector) taskReference(v any, path string) error {
	if v == nil {
		s.unresolved("operation_task_reference_missing")
		return nil
	}
	id, ok := v.(string)
	if !ok || !sourceID(id) {
		return ErrSourceBusiness
	}
	t, ok := s.tasks[id]
	if ok && (t.owner != s.owner || t.project != s.project) {
		return ErrSourceBusiness
	}
	if !ok {
		s.unresolved("operation_task_history_missing")
	}
	return s.emit("video_task", id, path, "video", s.project)
}
func (s *sourceSelector) operations(v any, path string) error {
	a, e := array(v)
	if e != nil {
		return e
	}
	for _, v := range a {
		m, e := object(v)
		if e != nil {
			return e
		}
		kind, ok := m["type"].(string)
		if !ok {
			return ErrSourceBusiness
		}
		switch kind {
		case "addTrack":
			t, e := object(m["track"])
			if e != nil {
				return e
			}
			if e = s.clips(t["clips"], path+"[].track.clips"); e != nil {
				return e
			}
		case "setAssetOrganization":
			if e = s.organization(m["organization"], path+"[].organization"); e != nil {
				return e
			}
		case "addClip":
			if e = s.clip(m["clip"], path+"[].clip"); e != nil {
				return e
			}
		case "updateClip":
			p, e := object(m["patch"])
			if e != nil {
				return e
			}
			if e = s.asset(p["fontAssetId"], path+"[].patch.fontAssetId"); e != nil {
				return e
			}
		case "restoreClipStates":
			if e = s.clips(m["clips"], path+"[].clips"); e != nil {
				return e
			}
		case "applyClipMerge", "undoClipMerge":
			if e = s.taskReference(m["taskId"], path+"[].taskId"); e != nil {
				return e
			}
		case "updateSettings", "updateTrack", "removeTrack", "reorderTrack", "removeClip", "duplicateClip", "rippleDelete", "unlinkClips", "moveClip", "trimClip", "setClipSpeed", "alignAudioSeam", "setAudioTransition", "splitClip", "linkClips", "separateClip", "addKeyframe", "updateKeyframe", "removeKeyframe", "setTransition", "addTransition", "updateTransition", "removeTransition": // graph/time/effects; no Source media-bearing fields
		default:
			s.unresolved("unknown_timeline_operation")
		}
	}
	return nil
}
func (s *sourceSelector) bindProject(id string) error {
	if id == "" {
		return nil
	}
	if !sourceID(id) {
		return ErrSourceBusiness
	}
	if owner, ok := s.projects[id]; ok && owner != s.owner {
		return ErrSourceBusiness
	}
	s.project = id
	return nil
}
func (s *sourceSelector) target(v any, path string) (string, error) {
	m, e := object(v)
	if e != nil {
		return "", e
	}
	key := "project_id"
	if path == "request_payload.target" {
		key = "projectId"
	}
	id, ok := m[key].(string)
	if m[key] != nil && !ok {
		return "", ErrSourceBusiness
	}
	if id != "" {
		if e = s.emit("external_project", id, path+"."+key, "visual", id); e != nil {
			return "", e
		}
	}
	return id, nil
}
func (s *sourceSelector) frozen(m map[string]any) error {
	allowed := map[string]bool{"document": true, "preset": true, "start_us": true, "end_us": true, "filename": true, "transparent": true, "video_bake": true, "preview": true, "files": true, "image_bake": true, "segments": true, "target": true}
	for key := range m {
		if !allowed[key] {
			s.unresolved("unknown_render_dispatch_field")
		}
	}

	branches := 0
	for _, k := range []string{"document", "image_bake", "segments"} {
		if _, ok := m[k]; ok {
			branches++
		}
	}
	if branches != 1 {
		s.unresolved("unknown_render_dispatch_shape")
	}
	if v, ok := m["document"]; ok {
		if e := s.timeline(v, "frozen.document"); e != nil {
			return e
		}
	}
	if v, ok := m["image_bake"]; ok {
		if _, e := object(v); e != nil {
			return e
		}
	} // Source chroma parameters, not IDs
	if m["files"] == nil {
		s.unresolved("render_dispatch_files_missing")
	}
	a, e := array(m["files"])
	if e != nil {
		return e
	}
	for _, v := range a {
		f, e := object(v)
		if e != nil {
			return e
		}
		if f["id"] == nil || f["id"] == "" {
			return ErrSourceBusiness
		}
		if e = s.asset(f["id"], "frozen.files[].id"); e != nil {
			return e
		}
	}
	a, e = array(m["segments"])
	if e != nil {
		return e
	}
	for _, v := range a {
		f, e := object(v)
		if e != nil {
			return e
		}
		if f["asset_id"] == nil || f["asset_id"] == "" {
			return ErrSourceBusiness
		}
		if e = s.asset(f["asset_id"], "frozen.segments[].asset_id"); e != nil {
			return e
		}
	}
	_, e = s.target(m["target"], "frozen.target")
	return e
}
func (s *sourceSelector) task(request, detail map[string]any, snapshot any) error {
	if e := s.timeline(snapshot, "snapshot_document"); e != nil {
		return e
	}
	if e := s.asset(s.row["output_asset_id"], "output_asset_id"); e != nil {
		return e
	}
	kind := sourceText(s.row["kind"])
	switch kind {
	case "media", "asset_bake":
		if request["assetId"] == nil || request["assetId"] == "" {
			s.unresolved("media_request_asset_missing")
		}
		if e := s.asset(request["assetId"], "request_payload.assetId"); e != nil {
			return e
		}
		if e := s.asset(detail["sourceAssetId"], "result_detail.sourceAssetId"); e != nil {
			return e
		}
	case "render", "preview_render": // source originals live in snapshot; cache/probe are sidefiles
	case "clip_merge":
		source, e := object(detail["source"])
		if e != nil {
			return e
		}
		for _, k := range []string{"clips", "neighbors"} {
			if e = s.clips(source[k], "result_detail.source."+k); e != nil {
				return e
			}
		}
		a, e := array(detail["sourceAssets"])
		if e != nil {
			return e
		}
		for _, v := range a {
			tuple, e := array(v)
			if e != nil || len(tuple) != 3 {
				return ErrSourceBusiness
			}
			if e = s.asset(tuple[0], "result_detail.sourceAssets[][0]"); e != nil {
				return e
			}
		}
	case "segment_export":
		// Source segments[].assetId means source until publication, then output.
		// Current status is not an eligibility filter: partial positives survive.
		destination := ""
		if v := detail["targetProjectId"]; v != nil {
			var ok bool
			destination, ok = v.(string)
			if !ok {
				return ErrSourceBusiness
			}
			if e := s.emit("external_project", destination, "result_detail.targetProjectId", "visual", destination); e != nil {
				return e
			}
		}
		if _, e := s.target(request["target"], "request_payload.target"); e != nil {
			return e
		}
		for _, k := range []string{"segments", "results"} {
			a, e := array(detail[k])
			if e != nil {
				return e
			}
			for _, v := range a {
				m, e := object(v)
				if e != nil {
					return e
				}
				id, ok := m["assetId"].(string)
				if m["assetId"] != nil && !ok {
					return ErrSourceBusiness
				}
				if destination != "" && (k == "results" || m["status"] == "completed") {
					if e = s.emit("asset", id, "result_detail."+k+"[].assetId", "visual", destination); e != nil {
						return e
					}
				} else if e = s.asset(m["assetId"], "result_detail."+k+"[].assetId"); e != nil {
					return e
				}
				if name, ok := m["outputFilename"].(string); ok {
					locatorProject := destination
					if locatorProject == "" {
						locatorProject = s.project
					}
					if e = s.emit("output_locator", name, "result_detail."+k+"[].outputFilename", "assets", locatorProject); e != nil {
						return e
					}
				}
			}
		}
	default:
		s.unresolved("unknown_video_task_kind")
	}
	if name, ok := detail["outputFilename"].(string); ok {
		return s.emit("output_locator", name, "result_detail.outputFilename", "assets", s.project)
	}
	return nil
}
func (s *sourceSelector) referenceChange(m map[string]any) error {
	allowed := map[string]bool{"request_id": true, "resource_kind": true, "resource_id": true, "expected_resource_revision": true, "asset_ids": true, "metadata_asset_ids": true, "carried_asset_ids": true, "video_file_rename": true, "video_file_removal": true}
	for key, v := range m {
		if !allowed[key] && v != nil {
			s.unresolved("unknown_video_reference_extension")
		}
	}

	kind, _ := m["resource_kind"].(string)
	if kind == "project" {
		id, ok := m["resource_id"].(string)
		if !ok || !sourceID(id) {
			return ErrSourceBusiness
		}
		if e := s.bindProject(id); e != nil {
			return e
		}
	}
	if kind != "project" && kind != "file-name" && kind != "file-removal" {
		s.unresolved("reference_mutation_project_scope_unknown")
	}

	if kind == "file-name" || kind == "file-removal" {
		key := "video_file_rename"
		if kind == "file-removal" {
			key = "video_file_removal"
		}
		v, e := object(m[key])
		if e != nil {
			return e
		}
		project, ok := v["project_id"].(string)
		if !ok || project == "" {
			s.unresolved("unknown_file_mutation_scope")
			return nil
		}
		if e = s.bindProject(project); e != nil {
			return e
		}
		for _, k := range []string{"asset_ids", "metadata_asset_ids", "carried_asset_ids"} {
			a, e := array(m[k])
			if e != nil || len(a) != 0 {
				return ErrSourceBusiness
			}
		}
		if e = s.asset(m["resource_id"], "change.resource_id"); e != nil {
			return e
		}
		if id, ok := v["render_id"].(string); ok {
			return s.emit("asset_write_receipt", id, "change."+key+".render_id", "assets", s.project)
		}
		if v["render_id"] != nil {
			return ErrSourceBusiness
		}
	}
	for _, k := range []string{"asset_ids", "metadata_asset_ids", "carried_asset_ids"} {
		if e := s.ids(m[k], "change."+k); e != nil {
			return e
		}
	}

	return nil
}
func (s *sourceSelector) selectRow() error {
	// Every Source JSON column is intentionally classified here. Descriptive
	// fields are parsed (including duplicate-key rejection) but never UUID-scanned.
	switch s.table {
	case "video_editor_projects":
		if e := s.emit("project", s.project, "id", "video", s.project); e != nil {
			return e
		}
		if id := sourceText(s.row["source_project_id"]); id != "" {
			service := sourceText(s.row["source_application"])
			if service == "" {
				s.unresolved("project_provenance_application_missing")
			}
			return s.emit("external_project", id, "source_project_id", service, id)
		}
	case "video_editor_timelines":
		v, e := s.value("document")
		if e != nil {
			return e
		}
		return s.timeline(v, "document")
	case "video_editor_operation_batches":
		v, e := s.value("operations")
		if e != nil {
			return e
		}
		return s.operations(v, "operations")
	case "video_editor_asset_metadata":
		for _, k := range []string{"probe", "default_effects"} {
			if _, e := s.object(k); e != nil {
				return e
			}
		}
		if e := s.asset(s.row["asset_id"], "asset_id"); e != nil {
			return e
		}
		for _, k := range []string{"proxy_filename", "thumbnail_filename", "waveform_filename"} {
			if e := s.emit("derivative_file", sourceText(s.row[k]), k, "rendering", s.project); e != nil {
				return e
			}
		}
	case "video_editor_tasks":
		request, e := s.object("request_payload")
		if e != nil {
			return e
		}
		detail, e := s.object("result_detail")
		if e != nil {
			return e
		}
		snapshot, e := s.value("snapshot_document")
		if e != nil {
			return e
		}
		return s.task(request, detail, snapshot)
	case "video_media_dispatches", "video_render_dispatches", "video_segment_deliveries":
		id := sourceText(s.row["task_id"])
		if t, ok := s.tasks[id]; ok && (t.owner != s.owner || t.project != s.project) {
			return ErrSourceBusiness
		}
		target := "rendering"
		kind := "rendering_export_job"
		if s.table == "video_media_dispatches" {
			kind = "rendering_media_job"
			if e := s.asset(s.row["asset_id"], "asset_id"); e != nil {
				return e
			}
		}
		if s.table == "video_segment_deliveries" {
			target = "visual"
			kind = "segment_delivery"
		}
		if e := s.emit(kind, id, "task_id", target, s.project); e != nil {
			return e
		}
		if s.table == "video_render_dispatches" {
			v, e := s.object("frozen")
			if e != nil {
				return e
			}
			// Source settle() deliberately clears terminal request inputs. A
			// settled preview retains just its retirement marker. These are
			// receipts, with the task's snapshots/outputs selected separately.
			if len(v) == 0 || len(v) == 1 && v["preview"] == true {
				settled, ok := s.row["settled"].(int64)
				if !ok || settled != 1 {
					return ErrSourceBusiness
				}
				if task, exists := s.tasks[id]; exists {
					if task.status != "completed" && task.status != "failed" && task.status != "cancelled" {
						return ErrSourceBusiness
					}
					if len(v) == 1 && task.kind != "preview_render" {
						return ErrSourceBusiness
					}
				}
				return nil
			}
			return s.frozen(v)
		}
	case "video_asset_intakes":
		return s.emit("asset_intake_receipt", sourceText(s.row["id"]), "id", "assets", s.project) // assertion/target_path are opaque capability/HTTP route, never parsed or followed
	case "video_motion_handoffs":
		p, e := s.object("payload")
		if e != nil {
			return e
		}
		if _, e = s.object("output_descriptor"); e != nil {
			return e
		}
		id, ok := p["remote_id"].(string)
		if id == "" {
			s.unresolved("motion_transfer_id_missing")
		}
		if p["remote_id"] != nil && !ok {
			return ErrSourceBusiness
		}
		if e = s.emit("motion_transfer", id, "payload.remote_id", "rendering", s.project); e != nil {
			return e
		}
		return s.asset(s.row["output_asset_id"], "output_asset_id")
	case "video_import_batches":
		m, e := s.object("result")
		if e != nil {
			return e
		}
		p, e := object(m["project"])
		if e != nil {
			return e
		}
		id, ok := p["id"].(string)
		if p["id"] != nil && !ok {
			return ErrSourceBusiness
		}
		if e = s.bindProject(id); e != nil {
			return e
		}
		if sourceID, ok := p["sourceProjectId"].(string); ok {
			service, _ := p["sourceApplication"].(string)
			if service == "" {
				s.unresolved("import_provenance_application_missing")
			}
			if e = s.emit("external_project", sourceID, "result.project.sourceProjectId", service, sourceID); e != nil {
				return e
			}
		}

		if e = s.ids(m["asset_ids"], "result.asset_ids"); e != nil {
			return e
		}
		if e = s.timeline(m["document"], "result.document"); e != nil {
			return e
		}
		return s.emit("snapshot_import_receipt", sourceText(s.row["batch_id"]), "batch_id", "assets", s.project)
	case "video_migration_receipts":
		_, e := s.object("receipt")
		return e // BatchReceipt hashes/counts only; no assets or execution authority
	case "video_reference_mutations":
		m, e := s.object("change")
		if e != nil {
			return e
		}
		if _, e = s.object("delivered_result"); e != nil {
			return e
		}
		if e = s.referenceChange(m); e != nil {
			return e
		}
		return s.emit("asset_reference_intent", sourceText(s.row["asset_intent_id"]), "asset_intent_id", "assets", s.project)
	default:
		s.unresolved("unclassified_known_business_table")
	}
	return nil
}
