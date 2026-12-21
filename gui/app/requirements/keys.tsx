"use client";

// Daftar kunci API mesin AI tersimpan (Settings → AI, di bawah "Engine & keys"):
// HANYA kunci mesin AI yang sudah dimasukkan (keputusan pemilik 21 Desember
// 2026), dipakai untuk apa, dan tombol ke form tempat mengubahnya.
// Engine hanya mengirim 4 huruf terakhir kunci (api/keys.go) — isinya tidak
// pernah sampai ke browser.

import { useEffect, useState } from "react";
import { eng } from "../engine";
import { useI18n } from "../i18n";
import type { MessageKey } from "../i18n";
import { useEngines } from "../engine-picker";

export type KeySlot = { id: string; name: string; use: string[]; set: boolean; tail?: string; env: string };

const USE: Record<string, MessageKey> = { engine: "keyUseEngine", transcribe: "keyUseTranscribe" };

export default function KeyList({ onEdit }: { onEdit: (k: KeySlot) => void }) {
  const { t } = useI18n();
  // Dimuat ulang tiap daftar mesin berubah: menyimpan kunci di form di atas
  // memanggil reload() mesin, jadi daftar ini ikut segar.
  const { engines } = useEngines();
  const [keys, setKeys] = useState<KeySlot[]>([]);
  useEffect(() => {
    fetch(eng("/api/keys")).then((r) => (r.ok ? r.json() : null))
      .then((d) => setKeys(((d?.keys ?? []) as KeySlot[]).filter((k) => k.set))).catch(() => setKeys([]));
  }, [engines]);
  if (keys.length === 0) return <p className="meta">{t("keyNone")}</p>;
  return (
    <ul className="item-list key-list">
      {keys.map((k) => (
        <li key={k.id}>
          <span className="grow">
            <p className="hi-title">{k.name}</p>
            <p className="meta">{k.use.map((u) => t(USE[u] ?? "keyUseEngine")).join(" · ")}</p>
          </span>
          <span className="key-state">{k.tail ? t("keySavedTail", { tail: k.tail }) : t("keySaved")}</span>
          <button type="button" className="ghost tiny" onClick={() => onEdit(k)}>{t("keyChange")}</button>
        </li>
      ))}
    </ul>
  );
}
