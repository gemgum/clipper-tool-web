"use client";

import { useEffect, useState } from "react";
import { eng } from "./engine";
import { useI18n } from "./i18n";
import { useAISettings } from "./ai";
import { useEngines } from "./engine-picker";

// Status di rail: pekerjaan berjalan = lencana Riwayat; masalah mesin AI = titik
// kuning/merah di Settings (keputusan pemilik 21 Desember 2026: tidak ada baris
// "AI ready" — yang tampil hanya peringatan & error).

type Kind = "clips" | "writer" | "captions" | "watermark";
export type Running = { kind: Kind; progress: number; created: string };


// useRunning: pekerjaan yang sedang jalan di keempat alat yang punya job latar.
// ponytail: polling 5 detik ke empat endpoint; ganti ke SSE bila terasa berat.
export function useRunning(): Running[] {
  const [list, setList] = useState<Running[]>([]);
  useEffect(() => {
    let alive = true;
    const get = (p: string) => fetch(eng(p)).then((r) => r.json()).catch(() => null);
    const poll = async () => {
      const [jobs, posts, caps, wms] = await Promise.all([get("/api/jobs"), get("/api/posts"), get("/api/captions"), get("/api/watermark")]);
      if (!alive) return;
      const out: Running[] = [];
      const add = (kind: Kind, arr: any[] | undefined) => (arr || []).forEach((j) => {
        if (j.status === "running" || j.status === "queued") out.push({ kind, progress: j.progress || 0, created: j.created_at });
      });
      add("clips", Array.isArray(jobs) ? jobs : []);
      add("writer", posts?.posts); add("captions", caps?.captions); add("watermark", wms?.jobs);
      setList(out);
    };
    poll();
    const id = setInterval(poll, 5000);
    return () => { alive = false; clearInterval(id); };
  }, []);
  return list;
}

// useAIAlert: masalah mesin AI untuk ikon Settings — null saat siap (tidak ada
// tanda apa pun). warn (kuning) = mesin belum diatur (kunci kosong); bad
// (merah) = mesin tidak terjangkau. Kalimatnya untuk tooltip + aria-label:
// titik saja tidak terbaca pembaca layar maupun orang buta warna.
export function useAIAlert(): { state: "warn" | "bad"; text: string } | null {
  const { t } = useI18n();
  const { data } = useAISettings();
  const { engines } = useEngines();
  const g = data?.global;
  if (!g) return null;
  const info = engines.find((e) => e.id === g.engine);
  if (g.engine === "heuristic" || info?.ready) return null;
  // Mesin lokal (Ollama dsb.) tidak pernah punya kunci: tidak menjawab = putus.
  return info && info.kind !== "local" && !info.has_key
    ? { state: "warn", text: `${t("navAINotSet")} · ${t("navAINotSetHint")}` }
    : { state: "bad", text: `${t("navAIDown")} · ${t("navAIDownHint")}` };
}
