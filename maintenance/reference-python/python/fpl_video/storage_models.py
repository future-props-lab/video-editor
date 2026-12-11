"""Explicit table declarations owned by this application and its components."""

import importlib


def models_for(service):
    if service == "video":
        from .editor.storage.models import (
            VideoEditorAssetMetadata,
            VideoEditorOperationBatch,
            VideoEditorProject,
            VideoEditorTask,
            VideoEditorTimeline,
        )
        from .editor.storage.service_models import (
            VideoAssetIntake,
            VideoImportBatch,
            VideoMediaDispatch,
            VideoMotionHandoff,
            VideoReferenceMutation,
            VideoRenderDispatch,
            VideoSegmentDelivery,
        )

        return (
            VideoEditorProject,
            VideoEditorTimeline,
            VideoEditorOperationBatch,
            VideoEditorAssetMetadata,
            VideoEditorTask,
            VideoReferenceMutation,
            VideoAssetIntake,
            VideoImportBatch,
            VideoMediaDispatch,
            VideoRenderDispatch,
            VideoSegmentDelivery,
            VideoMotionHandoff,
        )
    if service == "rendering":
        from .rendering.storage.service_models import (
            GalgameExportJob,
            MotionRenderJob,
            RenderingHistoryManifest,
            RenderingMigrationReceipt,
            VideoExportJob,
            VideoMediaJob,
        )

        return (
            MotionRenderJob,
            VideoMediaJob,
            VideoExportJob,
            GalgameExportJob,
            RenderingHistoryManifest,
            RenderingMigrationReceipt,
        )
    modules = {"video": "editor", "assets": "media"}
    return importlib.import_module(
        "fpl_video." + modules[service] + ".storage.service_models"
    ).MODELS
