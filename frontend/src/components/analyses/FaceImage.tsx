import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ImageViewer } from "../ui/image-viewer/ImageViewer";
import { getPairImageUrl } from "../../services/analyses";
import type { TraceLink } from "../../services/cases";

/** One side of a pair, in a viewer of its own to compare faces in: zoom, pan, brightness and contrast, each side
 * independent of the other. It is a face of a case (cut to its box by the server) or an enrolled person's photo,
 * loaded through the analysis by feature id, so a blind examiner's page needs nothing that says whose face it is. */
export default function FaceImage({
  caseId,
  analysisId,
  face,
  label,
}: {
  caseId: string;
  analysisId: number;
  face: TraceLink;
  label: string;
}) {
  const { t } = useTranslation();
  const [url, setUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const owned: string[] = [];
    (async () => {
      try {
        if (!face.featureId) throw new Error("no image");
        const src = await getPairImageUrl(caseId, analysisId, face.featureId);
        owned.push(src);
        if (!cancelled) setUrl(src);
      } catch {
        if (!cancelled) setFailed(true);
      }
    })();
    return () => {
      cancelled = true;
      for (const u of owned) URL.revokeObjectURL(u);
    };
  }, [caseId, analysisId, face]);

  return (
    <figure className="flex flex-col gap-2">
      <div className="h-[46vh] w-full overflow-hidden rounded-xl border border-gray-200 bg-gray-50 dark:border-gray-800 dark:bg-white/[0.03]">
        {url ? (
          <ImageViewer src={url} className="h-full w-full" showToolbar showZoomIndicator showFilters draggable />
        ) : (
          <span className="flex h-full items-center justify-center text-xs text-gray-400">{failed ? t("analyses.noImage") : t("common.loading")}</span>
        )}
      </div>
      <figcaption className="text-xs text-gray-500 dark:text-gray-400">{label}</figcaption>
    </figure>
  );
}
