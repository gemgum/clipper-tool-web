"use client";

// Riwayat hasil — DESIGN-Clipper-Lanjutan.md §6 (9 Oktober 2026). SATU daftar
// untuk kelima alat, disaring per alat lewat chip. Pekerjaan yang berjalan di
// atas (bisa dibatalkan), yang gagal menyebut tahap & sebabnya dengan jalan
// keluar, dan skor klip diberi keterangan arti — bukan singkatan terpotong.
//
// Sumbernya endpoint yang sudah ada: /api/jobs (klip), /api/cards (kartu),
// /api/posts (artikel), /api/captions, /api/watermark. Ketiga yang terakhir
// kini tersimpan di disk (<DataDir>/runs), jadi bertahan setelah aplikasi
// ditutup.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Download, FileText, History, Play, Trash2 } from "lucide-react";
import EmptyState from "../empty-state";
import { useConfirm } from "../confirm";
import PageHeader from "../page-header";
import Alerts from "../alerts";
import { eng, engineURL, post } from "../engine";
import { usePlayer } from "../video-player";
import { useI18n } from "../i18n";
import type { MessageKey } from "../i18n";
import { baseName } from "../file-list";
import { TOOL } from "../nav";

// Kegagalan dalam bahasa biasa. Pesan engine yang dikenali diterjemahkan jadi
// judul + kalimat + tombol yang sesuai jalan keluarnya; pesan aslinya tetap
// bisa dibuka di "Detail teknis". Yang tidak dikenali ditampilkan apa adanya.
type Fail = { title: MessageKey; text?: string; fix: "retry" | "programs" | "settings" | "tool"; tech: boolean };
function explain(why: string, t: (k: MessageKey, v?: Record<string, string | number>) => string): Fail {
  const stuck = why.match(/stuck repeating "(.*?)"/);
  if (stuck) return { title: "hiFailStuck", text: t("hiFailStuckText", { line: stuck[1] }), fix: "retry", tech: true };
  const model = why.match(/speech model "(.+?)" has not been downloaded/);
  if (model) return { title: "hiFailModel", text: t("hiFailModelText", { model: model[1] }), fix: "programs", tech: true };
  if (/Settings → Programs/.test(why)) return { title: "hiFailSetup", fix: "programs", tech: false };
  if (/Settings → AI engine/.test(why)) return { title: "hiFailSetup", fix: "settings", tech: false };
  return { title: "hiFail", fix: "retry", tech: false };
}

type Clip = { id: string; job_id: string; start: number; end: number; duration: number; score: number; title: string; status: string; error?: string };
type Job = { id: string; status: string; stage: string; progress: number; error?: string; created_at: string; updated_at?: string; input?: string; source?: string; clips?: Clip[] };
type Card = { id: string; made: string; bytes: number; file: string; zip: string; title?: string; source?: string; ratio?: string };
type BG<T> = { id: string; status: string; stage: string; progress: number; error?: string; created_at: string; result?: T };
type PostRes = { draft?: { title?: string; words?: number }; basket?: unknown; sources?: unknown[] };
type CapRes = { files: { name: string; txt?: string; error?: string }[] };
type WmRes = { files: { name: string; output?: string; error?: string }[] };

type Kind = "clips" | "cards" | "writer" | "captions" | "watermark";
// Klip di tempat sampah engine (GET /api/trash): bisa dipulihkan 7 hari.
type TrashItem = { id: string; job_id: string; input: string; clip: Clip; deleted_at: string; until: string };
type Entry = {
  key: string; kind: Kind; status: string; created: string; title: string;
  job?: Job; card?: Card; post?: BG<PostRes>; cap?: BG<CapRes>; wm?: BG<WmRes>;
};

// Nama alat = nama di rail (satu nama per alat, rancangan 10 November 2026).
const KIND_LABEL: Record<Kind, MessageKey> = Object.fromEntries(
  Object.entries(TOOL).map(([k, v]) => [k, v.label])) as Record<Kind, MessageKey>;
// Tahap engine → tahap yang dikenali operator (sama dengan layar proses klip).
const STAGE_LABEL: Record<string, MessageKey> = {
  extracting: "stageTranscribe", transcribing: "stageTranscribe", correcting: "stagePick",
  segmenting: "stagePick", scoring: "stagePick", rendering: "stageRender",
};
const fmtMin = (sec: number) => `${Math.floor(sec / 60)}:${String(Math.floor(sec % 60)).padStart(2, "0")}`;
const band = (s: number) => (s >= 75 ? "strong" : s >= 60 ? "medium" : "plain");

export default function HistoryPage() {
  const { t, lang } = useI18n();
  const [jobs, setJobs] = useState<Job[] | null>(null);
  const [cards, setCards] = useState<Card[]>([]);
  const [posts, setPosts] = useState<BG<PostRes>[]>([]);
  const [caps, setCaps] = useState<BG<CapRes>[]>([]);
  const [wms, setWms] = useState<BG<WmRes>[]>([]);
  const [filter, setFilter] = useState<Kind | "all" | "failed" | "trash">("all");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [trash, setTrash] = useState<TrashItem[]>([]);
  // Id tempat sampah dari penghapusan terakhir — tombol "Urungkan".
  const [undo, setUndo] = useState<string[]>([]);
  // Ganti saringan = pilihan dikosongkan: "Hapus N" tidak boleh ikut membuang
  // klip yang sedang tidak terlihat.
  const pickFilter = (f: typeof filter) => { setFilter(f); setPicked(new Set()); };
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const player = usePlayer();
  const [ask, confirmEl] = useConfirm();
  // Pratinjau kartu ukuran penuh: <dialog> bawaan (Esc & fokus diurus browser).
  const zoomRef = useRef<HTMLDialogElement>(null);
  const [zoom, setZoom] = useState("");
  const openZoom = (src: string) => { setZoom(src); zoomRef.current?.showModal(); };

  const load = useCallback(() => {
    const get = (p: string) => fetch(eng(p)).then((r) => r.json());
    get("/api/jobs").then((d) => setJobs(Array.isArray(d) ? d : [])).catch(() => { setError(t("engineUnreachable", { url: engineURL() })); setJobs([]); });
    get("/api/cards").then((d) => setCards(Array.isArray(d) ? d : [])).catch(() => {});
    get("/api/posts").then((d) => setPosts(d.posts || [])).catch(() => {});
    get("/api/captions").then((d) => setCaps(d.captions || [])).catch(() => {});
    get("/api/watermark").then((d) => setWms(d.jobs || [])).catch(() => {});
    get("/api/trash").then((d) => setTrash(Array.isArray(d) ? d : [])).catch(() => {});
  }, [t]);
  useEffect(load, [load]);
  // ?f=cards dsb.: tombol "My cards" & "Run in background" membuka saringannya
  // sendiri, bukan "All".
  useEffect(() => {
    const f = new URLSearchParams(window.location.search).get("f");
    if (f && (["clips", "cards", "writer", "captions", "watermark", "failed", "trash"] as string[]).includes(f)) setFilter(f as Kind | "failed" | "trash");
  }, []);
  // Yang berjalan diperbarui tiap 4 detik selama masih ada.
  const anyRunning = (jobs || []).some((j) => j.status === "running" || j.status === "queued")
    || [...posts, ...caps, ...wms].some((j) => j.status === "running");
  useEffect(() => {
    if (!anyRunning) return;
    const id = setInterval(load, 4000);
    return () => clearInterval(id);
  }, [anyRunning, load]);

  const entries = useMemo<Entry[]>(() => {
    const out: Entry[] = [];
    (jobs || []).forEach((j) => out.push({ key: `job/${j.id}`, kind: "clips", status: j.status, created: j.created_at, title: baseName(j.input || j.source || j.id), job: j }));
    cards.forEach((c) => out.push({ key: `card/${c.id}`, kind: "cards", status: "done", created: c.made, title: c.title || c.id, card: c }));
    posts.forEach((p) => out.push({ key: `post/${p.id}`, kind: "writer", status: p.status, created: p.created_at, title: p.result?.draft?.title || p.id, post: p }));
    caps.forEach((c) => out.push({ key: `cap/${c.id}`, kind: "captions", status: c.status, created: c.created_at, title: (c.result?.files || []).map((f) => f.name).join(", ") || c.id, cap: c }));
    wms.forEach((w) => out.push({ key: `wm/${w.id}`, kind: "watermark", status: w.status, created: w.created_at, title: (w.result?.files || []).map((f) => f.name).join(", ") || w.id, wm: w }));
    return out.sort((a, b) => (a.created < b.created ? 1 : -1));
  }, [jobs, cards, posts, caps, wms]);

  const isRunning = (e: Entry) => e.status === "running" || e.status === "queued";
  const isFailed = (e: Entry) => e.status === "error";
  const count = (f: typeof filter) => f === "trash" ? trash.length : entries.filter((e) => f === "all" ? true : f === "failed" ? isFailed(e) : e.kind === f && !isFailed(e)).length;
  const shown = filter === "trash" ? [] : entries.filter((e) => filter === "all" ? true : filter === "failed" ? isFailed(e) : e.kind === filter && !isFailed(e));
  const running = shown.filter(isRunning);
  const whyOf = (e: Entry) => e.job?.error || e.post?.error || e.cap?.error || e.wm?.error || "";
  // Kegagalan yang sama (alat + pesan) jadi SATU kartu "3 kali"; kartu itu
  // berdiri di tempat yang terbaru.
  const same = new Map<string, Entry[]>();
  shown.filter(isFailed).forEach((e) => {
    const k = e.kind + "\n" + whyOf(e);
    same.set(k, [...(same.get(k) || []), e]);
  });
  const rest = shown.filter((e) => !isRunning(e) && e.status !== "canceled"
    && (!isFailed(e) || same.get(e.kind + "\n" + whyOf(e))![0] === e));
  const [techOpen, setTechOpen] = useState<Set<string>>(new Set());

  const when = (iso: string) => {
    try { return new Date(iso).toLocaleString(lang === "id" ? "id-ID" : "en-GB", { day: "numeric", month: "long", hour: "2-digit", minute: "2-digit" }); } catch { return iso; }
  };
  const took = (a: string, b?: string) => {
    const s = (Date.parse(b || "") - Date.parse(a)) / 1000;
    return s > 0 ? t("hiTook", { m: Math.max(1, Math.round(s / 60)) }) : "";
  };
  const eta = (e: Entry) => {
    const p = e.job?.progress ?? e.post?.progress ?? e.cap?.progress ?? e.wm?.progress ?? 0;
    const el = (Date.now() - Date.parse(e.created)) / 1000;
    const rem = p > 0.05 ? (el * (1 - p)) / p : -1;
    return { pct: Math.round(p * 100), text: rem < 0 ? t("etaUnknown") : rem < 60 ? t("etaUnderMin") : t("etaAbout", { n: Math.round(rem / 60) }) };
  };

  const cancel = async (e: Entry) => {
    const url = e.kind === "clips" ? `/api/jobs/${e.job!.id}/cancel` : e.kind === "writer" ? `/api/posts/${e.post!.id}/cancel`
      : e.kind === "captions" ? `/api/captions/${e.cap!.id}/cancel` : `/api/watermark/${e.wm!.id}/cancel`;
    await post(url).catch(() => {});
    load();
  };
  const retry = async (e: Entry) => {
    try {
      await post(`/api/jobs/${e.job!.id}/retry`);
      load();
    } catch (err: any) { setError(err.message); }
  };

  // Pesan galat dari balasan engine. Tidak selalu JSON: engine yang lebih lama
  // dari GUI-nya membalas "404 page not found" untuk rute yang belum ia kenal.
  const failText = async (res: Response) => {
    const raw = await res.text().catch(() => "");
    try { return JSON.parse(raw).error || t("historyDeleteFailed"); }
    catch { return `${t("historyDeleteFailed")} (HTTP ${res.status}${raw ? ": " + raw.trim() : ""})`; }
  };

  // Hapus entri riwayat yang sudah berhenti (kartu gagal: semua kembarannya
  // sekaligus). Berkas hasilnya tidak ikut.
  const removeEntries = async (list: Entry[]) => {
    if (!(await ask(t("hiConfirmDelete")))) return;
    for (const e of list) {
      const url = e.kind === "clips" ? `/api/jobs/${e.job!.id}` : e.kind === "cards" ? `/api/cards/${e.card!.id}`
        : e.kind === "writer" ? `/api/posts/${e.post!.id}` : e.kind === "captions" ? `/api/captions/${e.cap!.id}` : `/api/watermark/${e.wm!.id}`;
      try { const res = await fetch(eng(url), { method: "DELETE" }); if (!res.ok) setError(await failText(res)); }
      catch (err: any) { setError(err.message); }
    }
    load();
  };

  const toggle = (k: string) => setPicked((p) => { const n = new Set(p); if (n.has(k)) n.delete(k); else n.add(k); return n; });
  const toggleAll = (keys: string[]) => setPicked((p) => {
    const n = new Set(p); const on = keys.every((k) => n.has(k));
    keys.forEach((k) => (on ? n.delete(k) : n.add(k))); return n;
  });
  const zipURL = (keys: string[]) => {
    const q = new URLSearchParams();
    keys.forEach((k) => (k.startsWith("card/") ? q.append("card", k.slice(5)) : q.append("clip", k)));
    return eng(`/api/download?${q.toString()}`);
  };
  // Konfirmasi menyebut APA yang dihapus (nama video · nomor klip), bukan
  // hanya jumlahnya. Klip masuk tempat sampah (7 hari); kartu berita tetap
  // terhapus permanen, dan kalimatnya mengatakan itu.
  const pickLabel = (k: string) => {
    if (k.startsWith("card/")) return cards.find((c) => c.id === k.slice(5))?.title || k.slice(5);
    const [jid, cid] = k.split("/");
    const name = baseName((jobs || []).find((j) => j.id === jid)?.input || jid);
    return `${cid} · ${name.length > 60 ? name.slice(0, 57) + "…" : name}`;
  };
  const removePicked = async () => {
    const keys = [...picked];
    const nCards = keys.filter((k) => k.startsWith("card/")).length, nClips = keys.length - nCards;
    const lines = keys.slice(0, 8).map((k) => "• " + pickLabel(k));
    if (keys.length > 8) lines.push(t("hiAndMore", { n: keys.length - 8 }));
    const head = [nClips > 0 && t("historyConfirm", { n: nClips }), nCards > 0 && t("historyConfirmCards", { n: nCards })].filter(Boolean).join(" ");
    if (keys.length === 0 || !(await ask(head + "\n\n" + lines.join("\n"), nCards > 0 ? undefined : t("hiMoveToTrash")))) return;
    setBusy(true); setError("");
    const ids: string[] = [];
    for (const k of keys) {
      const url = k.startsWith("card/") ? `/api/cards/${k.slice(5)}` : `/api/jobs/${k.split("/")[0]}/clips/${k.split("/")[1]}`;
      try {
        const res = await fetch(eng(url), { method: "DELETE" });
        if (!res.ok) setError(await failText(res));
        else if (!k.startsWith("card/")) { const id = (await res.json().catch(() => ({}))).trash_id; if (id) ids.push(id); }
      } catch (err: any) { setError(err.message); }
    }
    setUndo(ids); setPicked(new Set()); setBusy(false); load();
  };
  const restore = async (ids: string[]) => {
    setBusy(true); setError("");
    for (const id of ids) {
      try { await post(`/api/trash/${encodeURIComponent(id)}/restore`); }
      catch (err: any) { setError(err.message); }
    }
    setUndo((u) => u.filter((x) => !ids.includes(x))); setBusy(false); load();
  };

  const chips: (Kind | "all" | "failed" | "trash")[] = ["all", "clips", "cards", "writer", "captions", "watermark", "failed", "trash"];

  return (
    <div className="screen scroll clips-v2 history-v2">
      {player.el}
      <PageHeader title={t("tabHistory")} subtitle={t("hiSub")}>
        {undo.length > 0 && picked.size === 0 && (
          <button type="button" className="ghost" onClick={() => restore(undo)} disabled={busy}>{t("hiUndo", { n: undo.length })}</button>
        )}
        {picked.size > 0 && (
          <>
            <button type="button" className="danger" onClick={removePicked} disabled={busy}><Trash2 className="ico" aria-hidden="true" /> {t("hiDeletePicked", { n: picked.size })}</button>
            <a className="btn-primary big" href={zipURL([...picked])}><Download className="ico" aria-hidden="true" /> {t("hiDownloadPicked", { n: picked.size })}</a>
          </>
        )}
      </PageHeader>
      <Alerts items={[error && { kind: "error" as const, text: error }]} />

      {confirmEl}
      <dialog ref={zoomRef} className="hi-zoom" onClick={(e) => { if (e.target === e.currentTarget) zoomRef.current?.close(); }}>
        {/* eslint-disable-next-line @next/next/no-img-element */}
        {zoom && <img src={zoom} alt={t("hiPreview")} />}
        <button type="button" className="ghost" onClick={() => zoomRef.current?.close()}>{t("close")}</button>
      </dialog>

      <div className="hi-body">
        <div className="nc-chips" role="group" aria-label={t("tabHistory")}>
          {chips.filter((c) => c === "all" || c === filter || count(c) > 0).map((c) => (
            <button key={c} type="button" className={"chip-btn" + (filter === c ? " on" : "")} aria-pressed={filter === c}
              onClick={() => pickFilter(c)}>
              {c !== "all" && c !== "failed" && c !== "trash" && <span className={"k-dot k-" + c} aria-hidden="true" />}
              {c === "all" ? t("ncAll") : c === "failed" ? t("hiFailed") : c === "trash" ? t("hiTrash") : t(KIND_LABEL[c])} {count(c)}
            </button>
          ))}
        </div>

        {filter === "trash" && trash.map((x) => (
          <article key={x.id} className="card hi-job">
            <div className="hi-head">
              <span className="hi-badge k-clips">{t(KIND_LABEL.clips)}</span>
              <div className="grow">
                <p className="hi-title">{baseName(x.input || x.job_id)} · {x.clip.id}</p>
                <p className="meta">{t("hiTrashMeta", { del: when(x.deleted_at), until: when(x.until) })}</p>
              </div>
              <button type="button" className="ghost" onClick={() => restore([x.id])} disabled={busy}>{t("hiRestore")}</button>
            </div>
          </article>
        ))}

        {jobs !== null && (filter === "trash" ? trash.length === 0 : shown.length === 0) && (
          <section className="card">
            <EmptyState icon={History} title={t("historyEmpty")} description={t("historyEmptyHint")}
              action={<div className="hi-links">
                <Link className="btn-link" href="/">{t("tabClips")}</Link><Link className="btn-link" href="/news">{t("tabNews")}</Link>
                <Link className="btn-link" href="/writer">{t("tabWriter")}</Link><Link className="btn-link" href="/captions">{t("tabCaptions")}</Link>
                <Link className="btn-link" href="/watermark">{t("tabWatermark")}</Link>
              </div>} />
          </section>
        )}

        {running.map((e) => {
          const s = eta(e);
          const stage = e.job?.stage || e.post?.stage || e.cap?.stage || e.wm?.stage || "";
          return (
            <article key={e.key} className="card hi-job running">
              <div className="hi-head">
                <span className={"hi-badge k-" + e.kind}>{t(KIND_LABEL[e.kind])}</span>
                <div className="grow">
                  <p className="hi-title">{e.title}</p>
                  <p className="meta">{t("hiStarted", { t: when(e.created) })}{STAGE_LABEL[stage] ? ` · ${t(STAGE_LABEL[stage]).toLowerCase()}` : ""}</p>
                </div>
                <div className="hi-progress">
                  <div className="bar slim" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={s.pct}><div style={{ width: `${s.pct}%` }} /></div>
                  <p className="meta">{s.pct}% · {s.text}</p>
                </div>
                <button type="button" className="danger" onClick={() => cancel(e)}>{t("cancelRun")}</button>
              </div>
            </article>
          );
        })}

        {rest.map((e) => {
          if (isFailed(e)) {
            const why = whyOf(e);
            const group = same.get(e.kind + "\n" + why)!;
            const tool = t(KIND_LABEL[e.kind]);
            const f = explain(why, t);
            const stage = e.job?.stage ? STAGE_LABEL[e.job.stage] : undefined;
            const title = f.title === "hiFail" && stage ? t("hiFailAt", { tool, stage: t(stage).toLowerCase() }) : t(f.title, { tool });
            const span = group.length > 1 ? `${when(group[group.length - 1].created)} – ${when(e.created)}` : when(e.created);
            const open = techOpen.has(e.key);
            const fix = f.fix === "retry" && e.kind === "clips"
              ? <button type="button" className="primary" onClick={() => retry(e)}>{t("hiRetry")}</button>
              : f.fix === "programs" ? <Link className="btn-primary" href="/requirements?tab=programs">{t("hiOpenPrograms")}</Link>
              : f.fix === "settings" ? <Link className="btn-primary" href="/requirements?tab=ai">{t("hiOpenSettings")}</Link>
              : <Link className="btn-ghost" href={TOOL[e.kind].href}>{t("hiOpenTool", { tool })}</Link>;
            return (
              <article key={e.key} className="card hi-job failed">
                <div className="hi-head">
                  <span className={"hi-badge k-" + e.kind}>{tool}</span>
                  <div className="grow">
                    <p className="hi-title"><span className="hi-fail-tag">{t("hiFailedBadge")}</span> {title}</p>
                    <p className="meta">{group.length > 1 ? `${t("hiTimes", { n: group.length })} · ${span}` : span}</p>
                  </div>
                  {fix}
                  <button type="button" className="ghost" onClick={() => removeEntries(group)}>
                    <Trash2 className="ico" aria-hidden="true" /> {group.length > 1 ? t("hiDeleteN", { n: group.length }) : t("historyDelete")}</button>
                </div>
                <p className="hi-fail-text">{f.text ?? why}</p>
                {f.tech && <>
                  <button type="button" className="hi-tech-btn" aria-expanded={open}
                    onClick={() => setTechOpen((s) => { const n = new Set(s); if (n.has(e.key)) n.delete(e.key); else n.add(e.key); return n; })}>
                    {open ? t("hiTechHide") : t("hiTech")}</button>
                  {open && <code className="hi-tech">{why}</code>}
                </>}
              </article>
            );
          }
          if (e.kind === "clips") {
            const j = e.job!;
            const clips = (j.clips || []).slice().sort((a, b) => b.score - a.score);
            const keys = clips.filter((c) => c.status !== "failed").map((c) => `${j.id}/${c.id}`);
            const allOn = keys.length > 0 && keys.every((k) => picked.has(k));
            return (
              <article key={e.key} className="card hi-job">
                <div className="hi-head">
                  <span className="hi-badge k-clips">{t(KIND_LABEL.clips)}</span>
                  <div className="grow">
                    <p className="hi-title">{e.title}</p>
                    <p className="meta">{[when(e.created), took(j.created_at, j.updated_at), (clips.length === 1 ? t("nClipsOne") : t("nClipsLine", { n: clips.length }))].filter(Boolean).join(" · ")}</p>
                  </div>
                  {keys.length > 0 && (
                    <>
                      <label className="chk"><input type="checkbox" checked={allOn} onChange={() => toggleAll(keys)} /> {t("hiPickAll")}</label>
                      <a className="btn-ghost" href={zipURL(keys)}>{t("hiDownloadAll")}</a>
                    </>
                  )}
                </div>
                {clips.length > 0 && (
                  <>
                    <div className="hi-legend">
                      <span><b>{t("hiLegendScore")}</b> {t("hiLegendScoreText")}</span>
                      <span><b>{t("hiLegendHook")}</b> {t("hiLegendHookText")}</span>
                      <span><b>{t("hiLegendEmotion")}</b> {t("hiLegendEmotionText")}</span>
                      <span><b>{t("hiLegendClear")}</b> {t("hiLegendClearText")}</span>
                    </div>
                    <div className="hi-clips">
                      {clips.map((c, i) => {
                        const k = `${j.id}/${c.id}`;
                        const file = eng(`/api/jobs/${j.id}/clips/${c.id}/file`);
                        return (
                          <div key={c.id} className={"hi-clip" + (picked.has(k) ? " on" : "") + (c.status === "failed" ? " failed" : "")}>
                            <div className="hi-thumb">
                              {c.status !== "failed" && <video src={file + "#t=1"} preload="metadata" muted />}
                              {c.status !== "failed" && (
                                <button type="button" className="play-over" aria-label={t("playClip", { n: c.id })}
                                  onClick={() => player.open(file, c.title || c.id)}>
                                  <Play className="ico" aria-hidden="true" />
                                </button>
                              )}
                              {c.status !== "failed" && (
                                <input type="checkbox" className="hi-pick" checked={picked.has(k)} onChange={() => toggle(k)} aria-label={t("hiPickClip", { n: c.id })} />
                              )}
                              <span className={"g-score " + band(c.score)}>{t("hiScore", { n: c.score })}</span>
                              <span className="g-dur">{Math.round(c.duration)}s</span>
                            </div>
                            <div className="hi-clip-body">
                              <p className="hi-clip-title" title={c.title}>{c.status === "failed" ? `${t("clipFailed")}: ${c.error || ""}` : (c.title || t("hiClipN", { n: i + 1 }))}</p>
                              <p className="meta">{t("hiMinute", { a: fmtMin(c.start), b: fmtMin(c.end) })}</p>
                              {c.status !== "failed" && (
                                <div className="g-actions">
                                  <a className="btn-ghost" href={file} download={`${c.id}.mp4`}>{t("hiVideo")}</a>
                                  <a className="btn-ghost" href={file + "?variant=txt"} download={`${c.id}.txt`}>{t("hiText")}</a>
                                </div>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </>
                )}
              </article>
            );
          }
          if (e.kind === "cards") {
            const c = e.card!;
            const k = `card/${c.id}`;
            return (
              <article key={e.key} className="card hi-job">
                <div className="hi-head">
                  <input type="checkbox" checked={picked.has(k)} onChange={() => toggle(k)} aria-label={t("hiPickClip", { n: c.id })} />
                  <button type="button" className="hi-card-zoom" onClick={() => openZoom(eng(c.file))} aria-label={t("hiPreview")} title={t("hiPreview")}>
                    {/* eslint-disable-next-line @next/next/no-img-element */}
                    <img className="hi-card-thumb" src={eng(c.file)} alt="" loading="lazy" />
                  </button>
                  <span className="hi-badge k-cards">{t(KIND_LABEL.cards)}</span>
                  <div className="grow">
                    <p className="hi-title">{e.title}</p>
                    <p className="meta">{[when(e.created), c.source, t("hiCardMeta", { ratio: c.ratio || "9:16" })].filter(Boolean).join(" · ")}</p>
                  </div>
                  <a className="btn-ghost" href={eng(c.file)} download={`${c.id}.png`}><Download className="ico" aria-hidden="true" /> {t("downloadClip")}</a>
                </div>
              </article>
            );
          }
          if (e.kind === "writer") {
            const p = e.post!;
            return (
              <article key={e.key} className="card hi-job">
                <div className="hi-head">
                  <span className="hi-badge k-writer">{t(KIND_LABEL.writer)}</span>
                  <div className="grow">
                    <p className="hi-title">{e.title}</p>
                    <p className="meta">{[when(e.created), p.result?.draft?.words ? t("hiWords", { n: p.result.draft.words }) : ""].filter(Boolean).join(" · ")}</p>
                  </div>
                  <a className="btn-ghost" href={eng(`/api/posts/${p.id}/file?name=article`)} download><FileText className="ico" aria-hidden="true" /> {t("downloadClip")}</a>
                </div>
              </article>
            );
          }
          const files = (e.cap?.result?.files || e.wm?.result?.files || []) as { name: string; error?: string }[];
          const id = e.cap?.id || e.wm?.id || "";
          const path = e.kind === "captions" ? "captions" : "watermark";
          return (
            <article key={e.key} className="card hi-job">
              <div className="hi-head">
                <span className={"hi-badge k-" + e.kind}>{t(KIND_LABEL[e.kind])}</span>
                <div className="grow">
                  <p className="hi-title">{t("hiVideos", { n: files.length })}</p>
                  <p className="meta">{when(e.created)}</p>
                </div>
              </div>
              <ul className="hi-files">
                {files.map((f, i) => (
                  <li key={i}>
                    <span className="grow">{f.name}</span>
                    {f.error ? <span className="hi-why">{f.error}</span>
                      : <a className="btn-ghost" href={eng(`/api/${path}/${id}/file?i=${i}`)} download>{t("downloadClip")}</a>}
                  </li>
                ))}
              </ul>
            </article>
          );
        })}
      </div>
    </div>
  );
}
