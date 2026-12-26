import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { ConnectionState, EventsFrame } from "../types";

interface Options {
  enabled: boolean;
  streamKey?: string;
  startCursor: string;
  url: (cursor: string) => string;
  onEvents: (frame: EventsFrame) => void;
  onReset: (cursor?: string) => Promise<string>;
}

const MIN_DELAY = 1000;
const MAX_DELAY = 15000;

export function useEventStream(options: Options): ConnectionState {
  const [state, setState] = useState<ConnectionState>("connecting");
  const latest = useRef(options);
  useLayoutEffect(() => {
    latest.current = options;
  });
  const { enabled, streamKey } = options;

  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    setState("connecting");
    let closed = false;
    let delay = MIN_DELAY;
    let cursor = latest.current.startCursor;
    let source: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const schedule = (wait: number) => {
      timer = setTimeout(connect, wait);
    };

    const connect = () => {
      if (closed) {
        return;
      }
      const stream = new EventSource(latest.current.url(cursor));
      source = stream;
      const active = () => !closed && source === stream;
      stream.addEventListener("open", () => {
        if (active()) {
          delay = MIN_DELAY;
          setState("live");
        }
      });
      stream.addEventListener("events", (event) => {
        if (!active()) {
          return;
        }
        let frame: EventsFrame;
        try {
          frame = JSON.parse((event as MessageEvent<string>).data) as EventsFrame;
        } catch {
          return;
        }
        if (frame.cursor) {
          cursor = frame.cursor;
        }
        setState("live");
        latest.current.onEvents(frame);
      });
      stream.addEventListener("reset", (event) => {
        if (!active()) {
          return;
        }
        let resetCursor: string | undefined;
        try {
          const raw = (event as MessageEvent<string>).data;
          if (raw) {
            const parsed = JSON.parse(raw) as { cursor?: string };
            if (typeof parsed.cursor === "string" && parsed.cursor !== "") {
              resetCursor = parsed.cursor;
            }
          }
        } catch {
          resetCursor = undefined;
        }
        stream.close();
        setState("connecting");
        let wait = 0;
        latest.current
          .onReset(resetCursor)
          .then((next) => {
            if (next) {
              cursor = next;
            } else {
              wait = delay;
              delay = Math.min(delay * 2, MAX_DELAY);
            }
          })
          .catch(() => {
            wait = delay;
            delay = Math.min(delay * 2, MAX_DELAY);
          })
          .finally(() => {
            if (!closed) {
              schedule(wait);
            }
          });
      });
      stream.addEventListener("stream_error", () => {
        if (active()) {
          setState("reconnecting");
        }
      });
      stream.addEventListener("error", () => {
        if (!active()) {
          return;
        }
        stream.close();
        setState("reconnecting");
        schedule(delay);
        delay = Math.min(delay * 2, MAX_DELAY);
      });
    };

    connect();
    return () => {
      closed = true;
      clearTimeout(timer);
      source?.close();
    };
  }, [enabled, streamKey]);

  return state;
}
