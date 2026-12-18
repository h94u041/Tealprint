import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { CoreClient, TigIntentRow, TigRelations, TigReport } from "../api/client";
import type { Place } from "./place";
import type { KnownRefs } from "./refs";
import { docStandings, sentenceStates, standings, tigRows, type SentenceState, type Standing, type TigRow } from "./standing";
import { errorWords } from "./errors";

// What every screen reads about tig: one load, one answer. The block graph, the side
// bars, a block's tab, the document viewer and the problems panel all say the same
// thing because they all read this. And go(): the one way anything leads anywhere.

export interface TigView {
  client: CoreClient | null;
  rel: TigRelations | null;
  report: TigReport | null;
  intents: TigIntentRow[];
  files: string[];
  states: Map<string, SentenceState>;
  standings: Map<string, Standing>;
  docs: Map<string, Standing>;
  rows: TigRow[];
  known: KnownRefs;
  error: string | null;
  /** A decision was made: read everything again. */
  refresh: () => void;
}

const NOTHING_KNOWN: KnownRefs = { works: new Set(), intents: new Set(), files: new Set() };
const EMPTY: TigView = { client: null, rel: null, report: null, intents: [], files: [], states: new Map(), standings: new Map(), docs: new Map(), rows: [], known: NOTHING_KNOWN, error: null, refresh: () => {} };

const ViewCtx = createContext<TigView>(EMPTY);
export const TigViewProvider = ViewCtx.Provider;
export const useTigView = () => useContext(ViewCtx);

/** Loads what the screens read. The check itself is kept by the app; decisions read it again. */
export function useTigData(client: CoreClient | null, version: number, report: TigReport | null, recheck: () => void): TigView {
  const [rel, setRel] = useState<TigRelations | null>(null);
  const [intents, setIntents] = useState<TigIntentRow[]>([]);
  const [files, setFiles] = useState<string[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [tick, setTick] = useState(0);
  const recheckRef = useRef(recheck);
  recheckRef.current = recheck;

  useEffect(() => {
    setRel(null);
    setIntents([]);
    setFiles([]);
    if (!client) return;
    let alive = true;
    // Walking the project is not free: once per project, not on every event.
    client
      .files()
      .then((f) => alive && setFiles(f.files.map((x) => x.path)))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client]);

  useEffect(() => {
    if (!client) return;
    let alive = true;
    client
      .tigRelations()
      .then((r) => {
        if (!alive) return;
        setRel(r);
        setError(null);
      })
      .catch((e) => alive && setError(errorWords(e)));
    client
      .tigIntents()
      .then((i) => alive && setIntents(i))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, version, tick]);

  const refresh = useCallback(() => {
    setTick((n) => n + 1);
    recheckRef.current();
  }, []);

  const states = useMemo(() => sentenceStates(rel, report), [rel, report]);
  const blocks = useMemo(() => standings(rel, states), [rel, states]);
  const docs = useMemo(() => docStandings(rel, states), [rel, states]);
  const rows = useMemo(() => tigRows(rel, report, states), [rel, report, states]);
  const known = useMemo<KnownRefs>(
    () => ({
      works: new Set((rel?.commits ?? []).map((c) => c.short)),
      intents: new Set(intents.map((i) => i.short)),
      files: new Set(files),
    }),
    [rel, intents, files],
  );
  return useMemo(
    () => ({ client, rel, report, intents, files, states, standings: blocks, docs, rows, known, error, refresh }),
    [client, rel, report, intents, files, states, blocks, docs, rows, known, error, refresh],
  );
}

const GoCtx = createContext<((p: Place) => void) | null>(null);
export const GoProvider = GoCtx.Provider;
/** Leads anywhere; null outside the workbench (a window of its own has nowhere to go). */
export const useGo = () => useContext(GoCtx);

/** The blocks lit right now: under the pointer, or what the page shown is about. */
const LitCtx = createContext<Set<string>>(new Set());
export const LitProvider = LitCtx.Provider;
export const useLit = () => useContext(LitCtx);

const SetLitCtx = createContext<(ids: string[]) => void>(() => {});
export const SetLitProvider = SetLitCtx.Provider;
export const useSetLit = () => useContext(SetLitCtx);

/** A page says which blocks it is about; they stay lit on the graph while it is shown. */
const AmbientCtx = createContext<(owner: string, ids: string[] | null) => void>(() => {});
export const AmbientProvider = AmbientCtx.Provider;
export function useAmbient(owner: string, ids: string[]) {
  const set = useContext(AmbientCtx);
  const key = ids.join(",");
  useEffect(() => {
    set(owner, key ? key.split(",") : null);
    return () => set(owner, null);
  }, [owner, key, set]);
}
