"use client";

// Kartu setelan klip (rancangan "Redesain Video Clips", 14 Oktober 2026): enam
// tab sama lebar; panel tab terpilih selalu terbuka di bawahnya, dibagi bagian.
//
// Sejak laci "Advanced settings" dibuang, SEMUA setelan lanjutan tinggal di
// sini — tidak ada tempat kedua. AI engine hanya ditampilkan: mesin dipilih
// sekali di Settings (notes/39).

import { CaseSensitive, Cpu, Download, Droplet, Heading, Highlighter, ListPlus, Mic, Monitor, Scissors, Type } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { useRouter } from "next/navigation";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useI18n } from "./i18n";
import type { MessageKey } from "./i18n";
import { eng } from "./engine";
import Select from "./select";
import Stepper from "./stepper";
import Warn from "./warn";
import { Segmented, Toggle } from "./clip-steps";
import { useEngines } from "./engine-picker";
import { sameModel, useOllama } from "./ollama";
import type { Font, FontCheck } from "./preview-panel";
import { MarkHeadline, MarkLogoGroup, MarkTiming, type Mark } from "./mark";
import CaptionPresets, { NO_FX } from "./caption-presets";
import type { SubFx } from "./caption-presets";
import TabCard, { Group as Box, Row, Split } from "./tab-card";
import ColorPanel from "./color-panel";
import { useSticky } from "./persist";

export type WhisperModel = { name: string; size: string; downloaded: boolean };

// Zoom dibaca RELATIF terhadap titik awal modenya. Harus sama dengan engine/config.
//   fit    : mulai 0 (seluruh video masuk) → hanya bisa NAIK
//   center : mulai 100 (memenuhi bingkai)   → hanya bisa TURUN
export const ZOOM_MAX = 100, ZOOM_STEP = 5;
const ZOOM_BOUNDS: Record<string, { min: number; natural: number }> = {
  fit: { min: 0, natural: 0 },
  center: { min: 5, natural: 100 },
};
export const zoomBounds = (mode: string) => ZOOM_BOUNDS[mode] ?? ZOOM_BOUNDS.center;

type Key = "transcription" | "ai" | "clips" | "quality" | "style" | "motion" | "type" | "color" | "zoom";
// Semua setelan halaman: enam tab, satu panel selalu terbuka — bentuk halaman
// Watermark (acuan): tiap tab SATU grup, <Split> bila ada side (panel rincian
// kanan). row()/sw() yang sama dipakai di kedua sisi; CSS memindah labelnya ke
// atas di panel kanan.
//
// Susunan 10 November 2026 ("Clipper — warna nyaman & alur"): Clips = ISI klip
// (panjang), Video = BERKAS (resolusi, kualitas, FPS, folder, versi bersih) +
// bingkai, Logo dan Headline masing-masing satu tab seperti di Mark. "Post to"
// pindah ke atas pratinjau, tempat area amannya terlihat.
export type Group = "text" | "clips" | "video" | "logo" | "headline" | "ai";
const GROUPS: { key: Group; icon: LucideIcon; label: MessageKey; title: MessageKey; left: Key[]; mid?: Key[]; side?: Key }[] = [
  { key: "text", icon: Type, label: "mcTabSubtitle", title: "mcSecType", left: ["style", "motion"], mid: ["type"], side: "color" },
  { key: "clips", icon: Scissors, label: "mcSecClips", title: "mcSecClips", left: ["clips"] },
  { key: "video", icon: Monitor, label: "mcSecVideo", title: "mcSecVideo", left: ["quality"], side: "zoom" },
  // Logo & Headline digambar panel Mark sendiri (lihat render di bawah).
  { key: "logo", icon: Droplet, label: "wmLogoTitle", title: "wmLogoTitle", left: [] },
  { key: "headline", icon: Heading, label: "wmTabHeadline", title: "wmTabHeadline", left: [] },
  { key: "ai", icon: Cpu, label: "mcGroupAI", title: "mcSecTranscript", left: ["transcription"], side: "ai" },
];
// Tebal garis tepi sebagai tiga pilihan; angka lain = Custom (angka persisnya di panel Text).
const OUTLINES = [{ v: 3, k: "mcThin" }, { v: 5, k: "mcMedium" }, { v: 8, k: "mcThick" }] as const;
const SIZES = [{ v: 72, k: "sizeS" }, { v: 94, k: "sizeM" }, { v: 120, k: "sizeL" }] as const;
// Batas atas panjang klip (detik) yang ditunjukkan kotak angka: preset = batas
// atas labelnya (Auto = 120, ujung rentang auto di config.durationRange), angka
// lain = batas manual itu sendiri.
export const durationMax = (preset: string) => preset === "auto" ? 120 : Number(preset) || 120;

export default function MoreControls(p: {
  disabled?: boolean;
  addLog: (text: string) => void;
  web: boolean | null;
  // transkripsi & mesin
  model: string; setModel: (v: string) => void; models: WhisperModel[]; transcriber: string;
  engine: string; setEngine: (v: string) => void;
  llmModel: string; setLlmModel: React.Dispatch<React.SetStateAction<string>>;
  transcriptFix: boolean; setTranscriptFix: (v: boolean) => void;
  wordTiming: string; setWordTiming: (v: string) => void;
  terms: string; setTerms: (v: string) => void;
  // keluaran
  resolution: string; setResolution: (v: string) => void;
  quality: string; setQuality: (v: string) => void;
  fps: number; setFps: (v: number) => void;
  outputDir: string; setOutputDir: (v: string) => void; onPickOut: () => void;
  // huruf
  fonts: Font[]; subFont: string; setSubFont: (v: string) => void;
  fontManual: boolean; setFontManual: (v: boolean) => void; fontCheck: FontCheck | null; fontChecking: boolean;
  subColor: string; setSubColor: (v: string) => void;
  subSize: number; setSubSize: (v: number) => void;
  subOutline: number; setSubOutline: (v: number) => void;
  subSpeed: string; setSubSpeed: (v: string) => void;
  subBox: boolean; setSubBox: (v: boolean) => void;
  subUpper: boolean; setSubUpper: (v: boolean) => void;
  subFx: SubFx; setSubFx: (v: SubFx) => void;
  subMode: string; setSubMode: (v: string) => void;
  // bingkai
  reframe: string; setReframe: (v: string) => void;
  background: string; setBackground: (v: string) => void;
  zoom: number; setZoom: (v: number) => void;
  faceZoom: boolean; setFaceZoom: (v: boolean) => void;
  // watermark = Mark yang sama dengan halaman Mark & News (useMark)
  m: Mark; timed: boolean; setTimed: (v: boolean) => void; setError: (e: string) => void; onPickLogo: (i: number) => void;
  // gaya, ukuran, sorotan, dan jumlah/panjang klip
  subHighlight: string; setSubHighlight: (v: string) => void; pickSize: (v: number) => void;
  durationPreset: string; setDurationPreset: (v: string) => void;
  saveMode: string; setSaveMode: (v: string) => void;
}) {
  const { t } = useI18n();
  const router = useRouter();
  const { engines } = useEngines();
  const [open, setOpen] = useSticky<Group>("clips.group", "text");
  // Nama tab lama yang tersimpan di browser (output, layout, watermark) → tab pertama.
  const item = GROUPS.find((g) => g.key === open) ?? GROUPS[0];
  const bounds = zoomBounds(p.reframe);
  const faceMode = ["face", "split", "auto"].includes(p.reframe);
  const engineName = p.engine === "heuristic" ? t("offlineHeuristic") : (engines.find((e) => e.id === p.engine)?.name || p.engine);

  // --- Ollama: dipindah utuh dari panel laci lama. Hidup di badan komponen,
  // bukan di dalam panel, sebab efeknya harus jalan walau panelnya tertutup. ---
  const { engine, llmModel, setLlmModel, setEngine, setTranscriptFix, addLog } = p;
  const [pulling, setPulling] = useState(false);
  const [pullPct, setPullPct] = useState(-1);
  const ollamaActive = engine === "ollama";
  const { status: ollamaStatus, installed: ollamaInstalled, check: checkOllama } = useOllama(ollamaActive);
  const selectedOllama = useMemo(() => ollamaInstalled.find((m) => sameModel(m.name, llmModel)), [ollamaInstalled, llmModel]);
  // Nama disamakan dengan yang TERPASANG ("qwen2.5" → "qwen2.5:latest"); bila
  // pilihan belum terpasang, ambil yang siap lebih dulu.
  useEffect(() => {
    if (!ollamaStatus?.running || !ollamaInstalled.length) return;
    const match = ollamaInstalled.find((m) => sameModel(m.name, llmModel));
    if (match) { if (match.name !== llmModel) setLlmModel(match.name); return; }
    setLlmModel((ollamaInstalled.find((m) => m.ready) || ollamaInstalled[0]).name);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ollamaInstalled, ollamaStatus?.running]);
  // Tanpa Ollama, SETELAN AWAL jadi heuristik — sekali, saat status pertama
  // datang. Bukan penggantian mesin diam-diam saat job berjalan (notes/12).
  const autoPicked = useRef(false);
  useEffect(() => {
    if (autoPicked.current || ollamaStatus === null || !ollamaActive) return;
    autoPicked.current = true;
    if (!ollamaStatus.running) { setEngine("heuristic"); setTranscriptFix(false); addLog(t("logNoOllama")); }
  }, [ollamaStatus, ollamaActive, setEngine, setTranscriptFix, addLog, t]);
  // Unduhan model berjalan di LATAR engine; di sini cuma berlangganan kabarnya.
  const pullModel = useCallback(async () => {
    setPulling(true); setPullPct(-1);
    addLog(t("logPullStart", { model: llmModel }));
    try {
      const res = await fetch(eng(`/api/ollama/pull`), {
        method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ model: llmModel }),
      });
      if (!res.ok && res.status !== 409) throw new Error((await res.json()).error || "failed");
    } catch (e: any) { setPulling(false); addLog(t("logPullFailed", { error: e.message })); }
  }, [llmModel, addLog, t]);
  useEffect(() => {
    if (!ollamaActive) return;
    const es = new EventSource(eng(`/api/requirements/events`));
    es.addEventListener("install", (ev) => {
      const st = JSON.parse((ev as MessageEvent).data);
      if (!String(st.id || "").startsWith("llm-model:")) return;
      if (!st.done) { setPulling(true); setPullPct(st.value); return; }
      setPulling(false);
      if (st.error) addLog(t("logPullFailed", { error: st.error }));
      else { addLog(t("logPullDone", { model: String(st.id).slice(10) })); checkOllama(); }
    });
    return () => es.close();
  }, [ollamaActive, addLog, checkOllama, t]);
  const pullLabel = pullPct >= 0 ? `${t("downloading")} ${Math.round(pullPct * 100)}%` : t("downloading");
  const ollamaWarn = !ollamaActive ? null
    : ollamaStatus !== null && !ollamaStatus.running ? (
      <Warn>{t("ollamaNotDetected")} <code>ollama serve</code>
        <button type="button" className="ghost tiny" onClick={() => checkOllama()}>{t("recheck")}</button></Warn>
    ) : ollamaStatus?.running && !selectedOllama ? (
      <Warn>{t("modelNeedsDownload")}
        <button type="button" className="ghost tiny" onClick={pullModel} disabled={pulling}>
          {pulling ? pullLabel : <><Download className="ico" aria-hidden="true" /> {t("downloadModel")}</>}
        </button></Warn>
    ) : selectedOllama && !selectedOllama.ready ? (
      <Warn>{selectedOllama.note}
        <button type="button" className="ghost tiny" onClick={pullModel} disabled={pulling}>
          {pulling ? pullLabel : <><Download className="ico" aria-hidden="true" /> {t("downloadSelected")}</>}
        </button></Warn>
    ) : pulling ? <span className="meta">{pullLabel}</span> : null;

  // Satu baris: label di kiri, kendali di kanan (rancangan "tidy settings").
  const row = (label: MessageKey, control: React.ReactNode, note?: React.ReactNode, off?: boolean) => (
    <Row label={t(label)} note={note} off={off}>{control}</Row>
  );
  const sw = (toggle: React.ReactNode, note?: React.ReactNode) => (
    <div className="mc-r mc-r-sw">{toggle}{note && <span className="mc-note">{note}</span>}</div>
  );

  const word = p.subMode === "word";
  const body = (part: Key) => {
    switch (part) {
      case "transcription":
        return <>
          {p.transcriber === "whisper" && row("model", (
            <Select value={p.model} onChange={p.setModel} ariaLabel={t("mcTranscription")} options={p.models.map((m) => ({
              value: m.name, label: `Whisper ${m.name}`, note: m.downloaded ? m.size : t("modelNotDownloaded"),
            }))} />
          ))}
          {sw(<Toggle checked={p.transcriptFix} onChange={p.setTranscriptFix} label={t("transcriptFix")} desc={t("transcriptFixTip")} />,
            p.transcriptFix && engine === "heuristic" && t("transcriptFixNeedsLLM"))}
          {/* Istilah hanya dipakai tahap koreksi: tanpa koreksi barisnya mati, tidak hilang. */}
          {row("terms",
            <input id="terms" value={p.terms} placeholder={t("termsPlaceholder")} onChange={(e) => p.setTerms(e.target.value)} />, undefined, !p.transcriptFix)}
          {row("wordTiming", <Segmented label={t("wordTiming")} value={p.wordTiming} onChange={p.setWordTiming} options={[
            { value: "precise", name: t("wordTimingPrecise") }, { value: "whisper", name: t("wordTimingWhisper") },
          ]} />, t("wordTimingNote"))}
        </>;
      case "ai":
        return <>
          {/* Kartu mesin: nama + titik siap, model di bawahnya, tombol ke Setelan
              (mesin dipilih di sana, notes/39). Warn menempel di nama. */}
          {row("mcEngineRow", <div className="mc-engine">
            <span className="mc-engine-name">
              <span className={"mc-engine-dot" + (engine === "heuristic" || engines.find((e) => e.id === engine)?.ready ? " on" : "")} aria-hidden="true" />
              {engineName}{ollamaWarn}
            </span>
            {engine !== "heuristic" && llmModel && <span className="mc-engine-model">{llmModel}</span>}
            <button type="button" className="ghost tiny mc-engine-go" onClick={() => router.push("/requirements")}>{t("aiChangeInSettings")}</button>
          </div>)}
        </>;
      case "clips":
        return <>
          {/* Tiga pilihan cepat, lalu batas manual (detik) di baris sendiri; angka
              sendiri = tak ada pilihan yang menyala, engine memakai target_min/max. */}
          {row("clipLength", <div className="seg-fit"><Segmented label={t("clipLength")} value={p.durationPreset} onChange={p.setDurationPreset} options={[
            { value: "auto", name: t("lenAutoName") }, { value: "30", name: "15–30s" }, { value: "60", name: "30–60s" },
          ]} /></div>)}
          {row("clipMax", <Stepper value={durationMax(p.durationPreset)} onChange={(v) => p.setDurationPreset(String(v))} min={15} max={180} step={5} suffix="s" />,
            p.durationPreset === "auto" ? t("clipMaxAutoNote") : undefined)}
        </>;
      case "quality":
        return <>
          {row("resolution", <Segmented label={t("resolution")} value={p.resolution} onChange={p.setResolution} options={[
            { value: "720p", name: "720p" }, { value: "1080p", name: "1080p" }, { value: "1440p", name: "1440p" },
          ]} />)}
          {row("quality", <Segmented label={t("quality")} value={p.quality} onChange={p.setQuality} options={[
            { value: "draft", name: t("qualityDraft") }, { value: "hd", name: t("qualityHd") }, { value: "max", name: t("qualityMax") },
          ]} />)}
          {row("fps", <Segmented label={t("fps")} value={p.fps} onChange={p.setFps} options={[
            { value: 0, name: t("fpsSource") }, { value: 24, name: "24" }, { value: 30, name: "30" }, { value: 60, name: "60" },
          ]} />)}
          {/* Mode web: hasil selalu di folder server, jadi pilihan folder tidak bermakna. */}
          {p.web === false && row("outputDir",
            <div className="path-row">
              <input id="out-dir" value={p.outputDir} onChange={(e) => p.setOutputDir(e.target.value)} placeholder={t("outputDirPlaceholder")} />
              <button type="button" className="ghost" onClick={p.onPickOut}>{t("pickerGo")}…</button>
            </div>)}
          {sw(<Toggle checked={p.saveMode !== "burn"} onChange={(v) => p.setSaveMode(v ? "both" : "burn")} label={t("keepClean")} />)}
        </>;
      case "style":
        return <>
          {row("mcSecStyle", <div className="seg-fit"><Segmented label={t("step2Title")} value={p.subMode === "word" ? "normal" : p.subMode} onChange={p.setSubMode} options={[
            { value: "normal", name: t("styleNormalName"), icon: CaseSensitive },
            { value: "highlight", name: t("styleHighlightName"), icon: Highlighter },
            { value: "karaoke", name: t("styleKaraokeName"), icon: Mic },
            { value: "build", name: t("styleBuildName"), icon: ListPlus },
          ]} /></div>, undefined, word)}
          {/* Satu kata sekali tampil tidak punya halaman: gaya, kecepatan, dan
              tumpuk tidak berlaku — mati, tidak hilang. */}
          {row("subSpeed", <Segmented label={t("subSpeed")} value={p.subSpeed} onChange={p.setSubSpeed} options={[
            { value: "slow", name: t("speedSlow") }, { value: "normal", name: t("speedNormal") }, { value: "dense", name: t("speedDense") },
          ]} />, undefined, word)}
          {/* Gaya keempat; tiga lainnya di baris Style. */}
          {sw(<Toggle checked={p.subMode === "word"} onChange={(v) => p.setSubMode(v ? "word" : "highlight")} label={t("subWord")} />)}
        </>;
      case "motion": {
        const fx = (f: Partial<SubFx>) => p.setSubFx({ ...p.subFx, ...f });
        return <>
          {row("mcMotion", <Segmented label={t("mcMotion")} value={p.subFx.anim} onChange={(v) => fx({ anim: v })} options={[
            { value: "", name: t("fxNone") }, { value: "pop", name: t("fxPop") }, { value: "bounce", name: t("fxBounce") }, { value: "rise", name: t("fxRise") },
          ]} />)}
          {/* Kotak latar tidak berbayangan (engine: BorderStyle 3, Shadow 0). */}
          {row("mcShadow", <Segmented label={t("mcShadow")} value={p.subFx.shadow} onChange={(v) => fx({ shadow: v })} options={[
            { value: "", name: t("fxDefault") }, { value: "soft", name: t("fxSoft") }, { value: "hard", name: t("fxHard") }, { value: "none", name: t("fxNone") },
          ]} />, undefined, p.subBox)}
          {sw(<fieldset className="cp-plain" disabled={word}>
            <Toggle checked={p.subFx.stack} onChange={(v) => fx({ stack: v })} label={t("mcStack")} />
          </fieldset>)}
          {/* Warna berselang hanya berlaku di mode satu kata: mati, tidak hilang. */}
          {sw(<fieldset className="cp-plain" disabled={!word}>
            <Toggle checked={p.subFx.alternate} onChange={(v) => fx({ alternate: v })} label={t("mcAlternate")} desc={t("mcAlternateDesc")} />
          </fieldset>)}
        </>;
      }
      case "type":
        return <>
            {row("font", <>
              <Select value={p.fontManual ? "__manual__" : p.subFont} ariaLabel={t("font")}
                onChange={(v) => { if (v === "__manual__") { p.setFontManual(true); return; } p.setFontManual(false); p.setSubFont(v); }}
                options={[...p.fonts.map((f) => ({ value: f.name, label: f.name })), { value: "__manual__", label: t("fontOther") }]} />
              {/* Font di luar daftar dicek engine dulu; job menolaknya sampai lolos. */}
              {p.fontManual && <>
                <input value={p.subFont} spellCheck={false} aria-label={t("font")}
                  placeholder={t("fontPlaceholder")} onChange={(e) => p.setSubFont(e.target.value)} />
                <span className="mc-note">
                  {p.fontChecking ? t("fontChecking") : !p.fontCheck ? t("fontHint")
                    : p.fontCheck.valid ? t("fontFound", { family: p.fontCheck.family, source: p.fontCheck.source })
                    : p.fontCheck.error}
                </span>
              </>}
            </>)}
            {/* Tiga pilihan cepat + angka persisnya di sebelah (angka lain = tak
                ada pilihan yang menyala). */}
            {row("textSize", <div className="mc-combo">
              <Segmented label={t("textSize")} value={p.subSize} onChange={p.pickSize} options={SIZES.map((o) => ({ value: o.v, name: t(o.k) }))} />
              <Stepper value={p.subSize} onChange={p.setSubSize} min={24} max={200} step={2} />
            </div>)}
            {row("outline", <div className="mc-combo">
              <Segmented label={t("outline")} value={p.subOutline} onChange={p.setSubOutline} options={OUTLINES.map((o) => ({ value: o.v, name: t(o.k) }))} />
              <Stepper value={p.subOutline} onChange={p.setSubOutline} min={0} max={20} />
            </div>)}
            {sw(<Toggle checked={p.subBox} onChange={p.setSubBox} label={t("mcBox")} />)}
            {sw(<Toggle checked={p.subUpper} onChange={p.setSubUpper} label={t("mcUpper")} />)}
        </>;
      case "color":
        // Satu palet untuk dua sasaran: warna teks atau warna sorotan.
        return <ColorPanel targets={[
          { key: "text", name: t("mcColText"), value: p.subColor, set: p.setSubColor },
          // Sorot hanya dipakai karaoke, sorot kata, dan warna berselang.
          { key: "hl", name: t("mcColHl"), value: p.subHighlight, set: p.setSubHighlight,
            off: !(p.subMode === "karaoke" || p.subMode === "highlight" || (word && p.subFx.alternate)) },
        ]} />;
      case "zoom":
        return <>
          {/* Lima pilihan = Select (resep kartu setelan no. 3). Mode wajah
              (face/split/auto) memotong sendiri: zoom & latar mati, tidak hilang. */}
          {row("fitMode", <Select value={p.reframe} onChange={p.setReframe} ariaLabel={t("fitMode")} options={[
            { value: "center", label: t("fitCenter") }, { value: "fit", label: t("fitWhole") },
            { value: "face", label: t("fitFace") }, { value: "split", label: t("fitSplit") }, { value: "auto", label: t("fitAuto") },
          ]} />)}
          {row("zoom", <Stepper value={p.zoom} onChange={p.setZoom} min={bounds.min} max={ZOOM_MAX} step={ZOOM_STEP} suffix="%" />, undefined, faceMode)}
          {/* Auto zoom hanya bermakna di Follow face / Auto (split sudah rapat per panel): mati, tidak hilang. */}
          {row("faceZoom", <Toggle checked={p.faceZoom} onChange={p.setFaceZoom} label={t("faceZoomOn")} desc={t("faceZoomTip")} />,
            undefined, !(p.reframe === "face" || p.reframe === "auto"))}
          {/* Latar hanya berarti bila gambar tidak memenuhi bingkai (zoom < 100): mati, tidak hilang. */}
          {row("background", <Segmented label={t("background")} value={p.background} onChange={p.setBackground} options={[
            { value: "blur", name: t("backgroundBlur") }, { value: "black", name: t("backgroundBlack") },
          ]} />, p.zoom >= 100 ? t("bgWhenNote") : undefined, faceMode || p.zoom >= 100)}
        </>;
    }
    return null;
  };

  return (
    <TabCard label={t("mcTitle")} disabled={p.disabled} open={open} setOpen={setOpen}
      tabs={GROUPS.map(({ key, icon, label }) => ({ key, icon, label: t(label),
        // Peringatan Ollama terlihat walau tab AI tidak dipilih.
        alert: key === "ai" && ollamaWarn ? t("mcAIAlert") : undefined }))}>
      {/* Tab Watermark = panel Logo + Headline + waktu tampil milik Mark
          (mark.tsx), sama persis dengan halaman Mark; judul boleh dari LLM. */}
      {/* Tab Text: template gaya caption (kotak contoh, klik = dipakai) di atas
          setelan rincinya. */}
      {item.key === "text" && (
        <Box title={t("cpTitle")}>
          <CaptionPresets setError={p.setError}
            value={{ font: p.subFont, size: p.subSize, color: p.subColor, highlight: p.subHighlight, outline: p.subOutline, box: p.subBox, mode: p.subMode, upper: p.subUpper, fx: p.subFx }}
            onApply={(s) => {
              p.setFontManual(false); p.setSubFont(s.font); p.setSubSize(s.size); p.setSubColor(s.color); p.setSubHighlight(s.highlight);
              p.setSubOutline(s.outline); p.setSubBox(s.box); p.setSubMode(s.mode); p.setSubUpper(s.upper); p.setSubFx(s.fx ?? NO_FX);
            }} />
        </Box>
      )}
      {/* Logo & Headline = panel milik Mark (mark.tsx), sama persis dengan
          halaman Mark; judul boleh dari LLM. */}
      {item.key === "logo" ? <MarkLogoGroup m={p.m} web={p.web} setError={p.setError} openPicker={p.onPickLogo} />
        : item.key === "headline" ? <MarkHeadline m={p.m} llm timing={<MarkTiming timed={p.timed} setTimed={p.setTimed} m={p.m} />} />
        : (
        <Box title={t(item.title)}>
          {item.side ? (
            <Split side={body(item.side)} mid={item.mid?.map((k) => <Fragment key={k}>{body(k)}</Fragment>)}>
              {item.left.map((k) => <Fragment key={k}>{body(k)}</Fragment>)}
            </Split>
          ) : item.left.map((k) => <Fragment key={k}>{body(k)}</Fragment>)}
        </Box>
      )}
    </TabCard>
  );
}
