// @concord-file
// @concord-implements docs/feature/transcription/use-case/search-transcript.md
import { useEffect, useState } from "react";
import { errorMessage } from "./api";
import type { TranscriptStore } from "./transcript-store";
import type { Segment } from "./types";

type SearchLoad = {
  store: TranscriptStore;
  revision: number;
  attempt: number;
  needle: string;
} & ({ status: "ready"; items: Segment[] } | { status: "error"; error: string });

export function useTranscriptSearch({
  store,
  revision,
  query,
  anchor,
}: {
  store: TranscriptStore;
  revision: number;
  query: string;
  anchor: string | null;
}) {
  const [load, setLoad] = useState<SearchLoad | null>(null);
  const [attempt, setAttempt] = useState(0);
  const needle = query.trim();
  const enabled = needle.length > 0;
  const result =
    load?.store === store &&
    load.needle === needle &&
    load.revision === revision &&
    load.attempt === attempt
      ? load
      : null;
  const ready = result?.status === "ready";
  useEffect(() => {
    if (!enabled || ready) return;
    setLoad(null);
    const controller = new AbortController();
    void store
      .search(needle, controller.signal)
      .then((items) => {
        if (!controller.signal.aborted)
          setLoad({ store, needle, revision, attempt, status: "ready", items });
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setLoad({
            store,
            needle,
            revision,
            attempt,
            status: "error",
            error: errorMessage(error),
          });
      });
    return () => controller.abort();
  }, [store, revision, enabled, needle, ready, attempt]);

  const matches = enabled && result?.status === "ready" ? result.items : [];
  const currentIndex = matches.findIndex((segment) => segment.id === anchor);
  function adjacentMatch(direction: 1 | -1): string | null {
    if (matches.length === 0) return null;
    if (currentIndex < 0) return matches[direction > 0 ? 0 : matches.length - 1].id;
    return matches[(currentIndex + direction + matches.length) % matches.length].id;
  }
  return {
    status: !enabled ? "idle" : (result?.status ?? "loading"),
    error: enabled && result?.status === "error" ? result.error : "",
    matches,
    count: matches.length,
    currentIndex,
    adjacentMatch,
    retry: () => setAttempt((value) => value + 1),
  };
}
