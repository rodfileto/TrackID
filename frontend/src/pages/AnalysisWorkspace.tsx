import { Suspense, useCallback, useEffect, useState } from "react";
import { useParams } from "react-router";
import BackLink from "../components/common/BackLink";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import PageMeta from "../components/common/PageMeta";
import PageBreadcrumb from "../components/common/PageBreadCrumb";
import ComponentCard from "../components/common/ComponentCard";
import Badge from "../components/ui/badge/Badge";
import Button from "../components/ui/button/Button";
import FaceImage from "../components/analyses/FaceImage";
import ReportPanel from "../components/analyses/ReportPanel";
import { decisionColor, decisionValues, stageColor, typeKey } from "../components/analyses/labels";
import { useCurrentUser } from "../context/CurrentUserContext";
import {
  assessTrace,
  conclusionDecision,
  conclusions,
  addExaminerPairs,
  addToComparison,
  removeExaminerPair,
  getWorksheet,
  listCaseAnalyses,
  saveDraft,
  submitStep,
  suitabilities,
  type Analysis,
  type Conclusion,
  type DecisionValue,
  type PairView,
  type Suitability,
  type Worksheet,
  taskModality,
  traceKey,
  examinerListsPairs,
} from "../services/analyses";
import { listCaseMaterial, type MaterialTrace } from "../services/requests";
import AnalysisMaterialPanel from "../components/analyses/AnalysisMaterialPanel";
import type { TraceLink } from "../services/cases";
import TraceFaceSearchModal from "../components/cases/TraceFaceSearchModal";
import { extension } from "../extensions";

function pairKey(p: { featureA: string; featureB: string }): string {
  return `${p.featureA}|${p.featureB}`;
}

function describe(face: TraceLink, t: (key: string, opts?: Record<string, unknown>) => string, modality?: string): string {
  if (face.kind === "KNOWN") {
    return t("analyses.enrolled", { name: face.name ?? "?", personId: face.personId ?? "?" });
  }
  return t(traceKey(modality), { traceId: face.traceId ?? "?", caseId: face.caseId ?? "?" });
}

/** What a pair's decisions settle in this analysis, as the server does (reports' settled): the third examiner's
 * decision, or the first two when they agree; "" while it is open. */
function settledDecision(pair: PairView): string {
  const by = new Map(pair.decisions.map((d) => [d.step, d]));
  const third = by.get("INCONSISTENCE");
  if (third) return third.decision;
  const first = by.get("VERIFICATOR");
  const second = by.get("REVIEWER");
  return first && second && first.decision === second.decision && first.conclusion === second.conclusion ? second.decision : "";
}

/** The pairs of one questioned face, in the worksheet's order, with each pair's number in the whole list. A face
 * the matcher found no one for has none, and is still listed: its examiner may search for it. */
interface FaceGroup {
  key: string;
  /** The case's face, when the viewer may see the case's material. */
  face?: MaterialTrace;
  pairs: { pair: PairView; index: number }[];
}

function groupByFace(pairs: PairView[], faces: MaterialTrace[]): FaceGroup[] {
  const groups: FaceGroup[] = [];
  const byKey = new Map<string, FaceGroup>();
  const group = (key: string, face?: MaterialTrace) => {
    let g = byKey.get(key);
    if (!g) {
      g = { key, face, pairs: [] };
      byKey.set(key, g);
      groups.push(g);
    }
    return g;
  };
  pairs.forEach((pair, index) => {
    const key = pair.questioned.featureId ?? pairKey(pair);
    group(key, faces.find((f) => f.featureId === key)).pairs.push({ pair, index });
  });
  for (const face of faces) group(face.featureId, face);
  return groups;
}

/** One pair: the two faces side by side, what the matcher said, the decisions the viewer may see,
 * and -- when it is their step -- their own decision and notes. Blind (verification, inconsistence) shows only the
 * two images and the decision: no score, no matcher decision, nothing naming who or which case is
 * on them. */
function PairCard({
  caseId,
  analysisId,
  pair,
  index,
  editable,
  blind,
  comparison,
  modality,
  material,
  canAssess,
  canCompare,
  canRemove,
  onDecide,
  onAssess,
  onCompared,
}: {
  caseId: string;
  analysisId: number;
  pair: PairView;
  index: number;
  editable: boolean;
  blind: boolean;
  /** A facial comparison decides on the conclusion scale; a review or a fingerprint comparison on
   * POSITIVE/NEGATIVE/INCONCLUSIVE. */
  comparison: boolean;
  /** FACIAL or FINGERPRINT: how the case's traces are named. */
  modality: string;
  /** The questioned face's role and suitability, when the viewer may see them. */
  material?: MaterialTrace;
  canAssess: boolean;
  /** A coordinator, on a review's pair: it may be sent on to the case's comparison. */
  canCompare: boolean;
  /** The review's first examiner, examining, on a pair they added themselves: it may be taken back. */
  canRemove: boolean;
  /** Called after the pair was added to a comparison, one was opened with it, or it was taken back. */
  onCompared: () => void;
  onDecide: (pair: PairView, decision: DecisionValue, notes: string, conclusion?: Conclusion) => Promise<void>;
  onAssess: (traceId: number, suitability: Suitability) => Promise<void>;
}) {
  const { t } = useTranslation();
  const [notes, setNotes] = useState(pair.draft?.notes ?? "");
  const [saving, setSaving] = useState(false);
  const [comparing, setComparing] = useState(false);

  // The review indicates; the comparison concludes. A pair the review did not rule out goes on to the case's
  // comparison: the one open at its examination stage, or a new one.
  async function compare() {
    if (!pair.questioned.featureId || !pair.counterpart.featureId) return;
    setComparing(true);
    try {
      const { added } = await addToComparison(caseId, modality, [{ featureA: pair.questioned.featureId, featureB: pair.counterpart.featureId }]);
      toast.success(added ? t("analyses.pairsAdded", { count: 1 }) : t("analyses.comparisonOpened"));
      onCompared();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    } finally {
      setComparing(false);
    }
  }

  async function decide(decision: DecisionValue, conclusion?: Conclusion) {
    setSaving(true);
    try {
      await onDecide(pair, decision, notes, conclusion);
    } finally {
      setSaving(false);
    }
  }
  // A pair the examiner added and nothing was decided on goes back out of the review.
  async function remove() {
    setComparing(true);
    try {
      await removeExaminerPair(caseId, analysisId, { featureA: pair.featureA, featureB: pair.featureB });
      onCompared();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    } finally {
      setComparing(false);
    }
  }
  const buttonClass = (selected: boolean, decision: DecisionValue) =>
    `rounded-lg border px-4 py-2 text-sm font-medium transition-colors disabled:opacity-50 ${
      selected
        ? decision === "POSITIVE"
          ? "border-success-500 bg-success-500 text-white"
          : decision === "NEGATIVE"
            ? "border-error-500 bg-error-500 text-white"
            : "border-warning-500 bg-warning-500 text-white"
        : "border-gray-300 text-gray-700 hover:bg-gray-50 dark:border-gray-700 dark:text-gray-300 dark:hover:bg-white/[0.03]"
    }`;

  return (
    <div
      className={`rounded-2xl border p-4 ${
        pair.draft
          ? "border-gray-200 dark:border-gray-800"
          : editable
            ? "border-brand-300 dark:border-brand-800"
            : "border-gray-200 dark:border-gray-800"
      }`}
    >
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium text-gray-800 dark:text-white/90">
          {t("analyses.pairNumber", { n: index + 1 })}
        </span>
        {!blind && pair.score !== undefined && (
          <Badge size="sm" color="light">
            {t("analyses.score", { score: pair.score.toFixed(3) })}
          </Badge>
        )}
        {!blind && pair.systemDecision && (
          <Badge size="sm" color={decisionColor(pair.systemDecision)}>
            {t("analyses.system")}: {t(`analyses.decision.${pair.systemDecision}`)}
          </Badge>
        )}
        {!blind && pair.disputed && (
          <Badge size="sm" color="warning">
            {t("analyses.disputed")}
          </Badge>
        )}
        {!blind && !comparison && modality === "FACIAL" && !pair.systemDecision && (
          <Badge size="sm" color="info">
            {t("analyses.addedByExaminer")}
          </Badge>
        )}
        {canRemove && !pair.systemDecision && !pair.draft && pair.decisions.length === 0 && (
          <button type="button" disabled={comparing} onClick={() => void remove()} className="ml-auto text-xs text-gray-500 hover:text-error-500 disabled:opacity-50">
            {t("analyses.removePair")}
          </button>
        )}
        {canCompare && settledDecision(pair) !== "NEGATIVE" && (
          <Button size="sm" variant="outline" className="ml-auto" disabled={comparing} onClick={() => void compare()}>
            {t("caseIdentities.addToComparison")}
          </Button>
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <FaceImage
          caseId={caseId}
          analysisId={analysisId}
          face={pair.questioned}
          label={blind ? t("analyses.blindQuestioned") : describe(pair.questioned, t, modality)}
        />
        <FaceImage
          caseId={caseId}
          analysisId={analysisId}
          face={pair.counterpart}
          label={blind ? t("analyses.blindReference") : describe(pair.counterpart, t, modality)}
        />
      </div>

      {!blind && pair.decisions.length > 0 && (
        <ul className="mt-3 space-y-1">
          {pair.decisions.map((d) => (
            <li key={d.step} className="flex flex-wrap items-center gap-2 text-sm text-gray-600 dark:text-gray-400">
              <span>{t(`analyses.step.${d.step}`)}</span>
              <Badge size="sm" color={decisionColor(d.decision)}>
                {d.conclusion ? t(`analyses.conclusion.${d.conclusion}`) : t(`analyses.decision.${d.decision}`)}
              </Badge>
              <span>{d.username}</span>
              {d.notes && <span className="italic">“{d.notes}”</span>}
            </li>
          ))}
        </ul>
      )}

      {!blind && material?.role === "QUESTIONED" && (
        <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
          <span className="text-gray-500 dark:text-gray-400">{t("analyses.suitabilityLabel")}:</span>
          {canAssess ? (
            <select
              value={material.suitability ?? ""}
              onChange={(event) => void onAssess(material.traceId, event.target.value as Suitability)}
              className="h-9 rounded-lg border border-gray-300 bg-transparent px-3 text-sm text-gray-800 dark:border-gray-700 dark:bg-gray-900 dark:text-white/90"
            >
              <option value="" disabled>
                {t("analyses.suitability.none")}
              </option>
              {suitabilities.map((s) => (
                <option key={s} value={s}>
                  {t(`analyses.suitability.${s}`)}
                </option>
              ))}
            </select>
          ) : (
            <Badge size="sm" color={material.suitability === "SUITABLE" ? "success" : material.suitability ? "warning" : "light"}>
              {t(`analyses.suitability.${material.suitability ?? "none"}`)}
            </Badge>
          )}
        </div>
      )}

      {editable && (
        <div className="mt-4 space-y-3">
          <textarea
            rows={2}
            value={notes}
            onChange={(event) => setNotes(event.target.value)}
            onBlur={() => {
              if (pair.draft && notes !== (pair.draft.notes ?? "")) void decide(pair.draft.decision, pair.draft.conclusion);
            }}
            placeholder={t("analyses.notesPlaceholder")}
            className="w-full rounded-lg border border-gray-300 bg-transparent px-4 py-2.5 text-sm text-gray-800 shadow-theme-xs focus:border-brand-300 focus:outline-hidden focus:ring-3 focus:ring-brand-500/10 dark:border-gray-700 dark:bg-gray-900 dark:text-white/90"
          />
          <div className="flex flex-wrap gap-2">
            {comparison
              ? conclusions.map((value) => (
                  <button
                    key={value}
                    type="button"
                    disabled={saving}
                    onClick={() => void decide(conclusionDecision(value), value)}
                    className={buttonClass(pair.draft?.conclusion === value, conclusionDecision(value))}
                  >
                    {t(`analyses.conclusion.${value}`)}
                  </button>
                ))
              : decisionValues.map((value) => (
                  <button
                    key={value}
                    type="button"
                    disabled={saving}
                    onClick={() => void decide(value)}
                    className={buttonClass(pair.draft?.decision === value, value)}
                  >
                    {t(`analyses.decision.${value}`)}
                  </button>
                ))}
          </div>
          {comparison && <p className="text-xs text-gray-500 dark:text-gray-400">{t("analyses.conclusionHint")}</p>}
        </div>
      )}
    </div>
  );
}

export default function AnalysisWorkspace() {
  const { t } = useTranslation();
  const { caseId = "", analysisId = "" } = useParams<{ caseId: string; analysisId: string }>();
  const id = Number(analysisId);
  const { user, isCoordinator } = useCurrentUser();
  const [worksheet, setWorksheet] = useState<Worksheet | null>(null);
  const [analysis, setAnalysis] = useState<Analysis | null>(null);
  const [material, setMaterial] = useState<MaterialTrace[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // The questioned face whose search dialog is open.
  const [searchFor, setSearchFor] = useState<MaterialTrace | null>(null);

  const load = useCallback(async () => {
    try {
      // While the viewer works it blind the case's analyses are closed to them (403): they name the
      // other examiners.
      const ws = await getWorksheet(caseId, id);
      const list = ws.blind ? [] : await listCaseAnalyses(caseId);
      setMaterial(ws.blind ? [] : await listCaseMaterial(caseId));
      setWorksheet(ws);
      setAnalysis(list.find((a) => a.id === id) ?? null);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("analyses.loadError"));
    }
  }, [caseId, id, t]);

  useEffect(() => {
    void load();
  }, [load]);

  async function onDecide(pair: PairView, decision: DecisionValue, notes: string, conclusion?: Conclusion) {
    try {
      await saveDraft(caseId, id, pair, decision, notes, conclusion);
      setWorksheet((ws) => {
        if (!ws) return ws;
        const pairs = ws.pairs.map((p) =>
          pairKey(p) === pairKey(pair) ? { ...p, draft: { decision, notes, conclusion } } : p,
        );
        return { ...ws, pairs, drafted: pairs.filter((p) => p.draft).length };
      });
      // Deciding positive or negative says the face could be compared: the first examiner's decision records it
      // as suitable when they had not assessed it yet. An assessment they made stands, and an inconclusive
      // decision says nothing of the image.
      const face = materialByFeature.get(pair.questioned.featureId ?? "");
      if (canAssess && face?.role === "QUESTIONED" && !face.suitability && (decision === "POSITIVE" || decision === "NEGATIVE")) {
        await assessTrace(caseId, id, face.traceId, "SUITABLE", "");
        setMaterial((list) => list.map((m) => (m.traceId === face.traceId ? { ...m, suitability: "SUITABLE" } : m)));
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    }
  }

  async function onSubmit() {
    if (!window.confirm(t("analyses.submitConfirm"))) return;
    setBusy(true);
    try {
      const result = await submitStep(caseId, id);
      toast.success(t("analyses.submitted", { stage: t(`analyses.stage.${result.stage}`) }));
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    } finally {
      setBusy(false);
    }
  }

  async function onAssess(traceId: number, suitability: Suitability) {
    try {
      await assessTrace(caseId, id, traceId, suitability, "");
      setMaterial((list) => list.map((m) => (m.traceId === traceId ? { ...m, suitability } : m)));
      toast.success(t("analyses.suitabilitySaved"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    }
  }

  // Blind verification: the verifier sees only the images and makes the decision -- no case, no
  // links to it or its clusters, no scores (FISWG: verification without contextual information).
  const blind = worksheet?.blind ?? false;
  const title = blind
    ? t("analyses.blindTitle")
    : analysis
    ? t("analyses.workspaceTitle", { type: t(typeKey(analysis.type)), sequence: analysis.sequence, caseId })
    : t("analyses.workspaceTitleShort", { caseId });
  const editable = !!worksheet?.yourStep;
  const firstExaminer = !!analysis && analysis.examiners.VERIFICATOR?.userId === user?.id;
  const canIssue = !!analysis && analysis.status === "OPEN" && analysis.stage === "REPORT" && firstExaminer;
  // The first examiner records image quality while they examine, and until the report is issued.
  const canAssess = !blind && !!analysis && analysis.status === "OPEN" && firstExaminer &&
    (worksheet?.yourStep === "VERIFICATOR" || analysis.stage === "REPORT");
  // A facial review lists every candidate of every questioned face: they are read a face at a time. The blind
  // examiner keeps the plain list, which says nothing of how the pairs relate.
  const facesGrouped = !blind && worksheet?.type === "FACIAL_REVIEW";
  // The coordinator sends a review's pair on to the comparison from here (it was the case page's identities card).
  const canCompare = facesGrouped && isCoordinator;
  // The review's first examiner, while examining, searches the register from a face and adds what they find to the
  // review (analyses.AddExaminerPairs): the matcher's candidates are where the review starts, not all it may hold.
  const canAdd = facesGrouped && worksheet?.status === "OPEN" && worksheet?.stage === "EXAMINATION" && worksheet?.yourStep === "VERIFICATOR";
  const questionedFaces = facesGrouped ? material.filter((m) => m.role === "QUESTIONED") : [];
  const pairedWith = (featureId: string) =>
    (worksheet?.pairs ?? []).filter((p) => p.questioned.featureId === featureId).map((p) => p.counterpart.featureId ?? "");
  async function addPair(face: MaterialTrace, counterpart: string) {
    try {
      await addExaminerPairs(caseId, id, [{ featureA: face.featureId, featureB: counterpart }]);
      toast.success(t("analyses.pairAddedToReview"));
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("analyses.saveError"));
    }
  }
  const materialByFeature = new Map(material.map((m) => [m.featureId, m]));
  const showReport = !blind && !!analysis && (analysis.stage === "REPORT" || analysis.status === "CLOSED");
  // The first examiner of a fingerprint examination marks the material and lists the pairs while
  // examining (docs/scene-examination-plan.md, decision 6).
  const listsPairs = !blind && !!analysis && examinerListsPairs(analysis.type) && worksheet?.yourStep === "VERIFICATOR" &&
    analysis.stage === "EXAMINATION";

  return (
    <>
      <PageMeta title={`${title} | TrackID`} description={t("analyses.metaDescription")} />
      <PageBreadcrumb pageTitle={title} />

      <div className="mb-6">
        {blind ? (
          <BackLink fallback="/analyses" label={t("analyses.backToMyAnalyses")} />
        ) : (
          <BackLink fallback={`/cases/${encodeURIComponent(caseId)}`} label={t("analyses.backToCase", { caseId })} />
        )}
      </div>

      {error && <p className="text-sm text-error-500">{error}</p>}

      {worksheet && (
        <div className="space-y-6">
          <ComponentCard title={t("analyses.status")}>
            <div className="flex flex-wrap items-center gap-3">
              <Badge size="sm" color={stageColor(worksheet.stage, worksheet.status)}>
                {worksheet.status === "CLOSED" ? t("analyses.closed") : t(`analyses.stage.${worksheet.stage}`)}
              </Badge>
              {worksheet.yourStep && (
                <Badge size="sm" color="primary">
                  {t("analyses.yourStep", { step: t(`analyses.step.${worksheet.yourStep}`) })}
                </Badge>
              )}
              {!blind && analysis?.report.number && (
                <Badge size="sm" color="success">
                  {t("analyses.reportNumber", { number: analysis.report.number })}
                </Badge>
              )}
              {editable && (
                <span className="text-sm text-gray-600 dark:text-gray-400">
                  {t("analyses.progress", { drafted: worksheet.drafted, total: worksheet.pairs.length })}
                </span>
              )}
              <div className="ml-auto flex gap-2">
                {editable && (
                  <Button size="sm" onClick={() => void onSubmit()} disabled={busy || worksheet.drafted < worksheet.pairs.length}>
                    {t("analyses.submit")}
                  </Button>
                )}

              </div>
            </div>
            {worksheet.yourStep === "REVIEWER" && (
              <p className="mt-3 text-sm text-gray-500 dark:text-gray-400">{t("analyses.blindHint")}</p>
            )}
            {worksheet.yourStep === "INCONSISTENCE" && (
              <p className="mt-3 text-sm text-gray-500 dark:text-gray-400">{t("analyses.inconsistenceHint")}</p>
            )}
            {!editable && !canIssue && worksheet.status === "OPEN" && (
              <p className="mt-3 text-sm text-gray-500 dark:text-gray-400">{t("analyses.readOnlyHint")}</p>
            )}
          </ComponentCard>

          {showReport && analysis && (
            <ReportPanel
              caseId={caseId}
              analysisId={id}
              canWrite={canIssue}
              canDeliver={!!user?.coordinator || analysis.report.issuedBy === user?.username}
              onIssued={() => void load()}
            />
          )}

          {listsPairs && (
            <AnalysisMaterialPanel caseId={caseId} analysisId={id} material={material} pairs={worksheet.pairs} onChanged={load} />
          )}

          {worksheet.pairs.length === 0 && questionedFaces.length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">
              {worksheet.type === "CRIME_SCENE_EXAMINATION" ? t("analyses.noPairsScene") : t("analyses.noPairs")}
            </p>
          ) : (
            (facesGrouped
              ? groupByFace(worksheet.pairs, questionedFaces)
              : [{ key: "all", face: undefined, pairs: worksheet.pairs.map((pair, index) => ({ pair, index })) }]
            ).map((group) => {
              const leads = group.pairs.filter(({ pair }) => settledDecision(pair) === "POSITIVE").length;
              const open = group.pairs.filter(({ pair }) => settledDecision(pair) === "").length;
              return (
                <section key={group.key} className="space-y-4">
                  {facesGrouped && (
                    <div className="flex flex-wrap items-center gap-2 border-b border-gray-200 pb-2 dark:border-gray-800">
                      <h3 className="text-base font-medium text-gray-800 dark:text-white/90">
                        {group.pairs.length > 0
                          ? describe(group.pairs[0].pair.questioned, t, "FACIAL")
                          : t(traceKey("FACIAL"), { traceId: group.face?.traceId ?? "?", caseId })}
                      </h3>
                      <Badge size="sm" color="light">
                        {t("analyses.faceGroup.candidates", { count: group.pairs.length })}
                      </Badge>
                      {leads > 0 && (
                        <Badge size="sm" color="success">
                          {t("analyses.faceGroup.leads", { count: leads })}
                        </Badge>
                      )}
                      {open > 0 && (
                        <Badge size="sm" color="warning">
                          {t("analyses.faceGroup.open", { count: open })}
                        </Badge>
                      )}
                      {canAdd && group.face && (
                        <Button size="sm" variant="outline" className="ml-auto" onClick={() => setSearchFor(group.face ?? null)}>
                          {t("analyses.searchRegister")}
                        </Button>
                      )}
                    </div>
                  )}
                  {facesGrouped && group.pairs.length === 0 && (
                    <p className="text-sm text-gray-500 dark:text-gray-400">{t(canAdd ? "analyses.faceGroup.noneSearch" : "analyses.faceGroup.none")}</p>
                  )}
                  {facesGrouped &&
                    group.face &&
                    (extension.reviewFacePanels ?? []).map((Panel, panelIndex) => (
                      <Suspense key={panelIndex} fallback={null}>
                        <Panel
                          caseId={caseId}
                          analysisId={id}
                          traceId={group.face!.traceId}
                          featureId={group.face!.featureId}
                          canAdd={canAdd}
                          paired={pairedWith(group.face!.featureId)}
                          onChanged={() => void load()}
                        />
                      </Suspense>
                    ))}
                  {group.pairs.map(({ pair, index }) => (
                    <PairCard
                      key={pairKey(pair)}
                      caseId={caseId}
                      analysisId={id}
                      pair={pair}
                      index={index}
                      editable={editable}
                      blind={blind}
                      comparison={worksheet.type === "FACIAL_COMPARISON"}
                      modality={taskModality(worksheet.type)}
                      material={materialByFeature.get(pair.questioned.featureId ?? "")}
                      canAssess={canAssess}
                      canCompare={canCompare}
                      canRemove={canAdd}
                      onDecide={onDecide}
                      onAssess={onAssess}
                      onCompared={() => void load()}
                    />
                  ))}
                </section>
              );
            })
          )}
        </div>
      )}

      {searchFor && (
        <TraceFaceSearchModal
          caseId={caseId}
          traceId={searchFor.traceId}
          label={t(traceKey("FACIAL"), { traceId: searchFor.traceId, caseId })}
          onClose={() => setSearchFor(null)}
          review={{
            analysisId: id,
            paired: new Set(pairedWith(searchFor.featureId).map(Number).filter((n) => Number.isInteger(n) && n > 0)),
            onAdd: (identityFileId) => addPair(searchFor, String(identityFileId)),
          }}
        />
      )}
    </>
  );
}
