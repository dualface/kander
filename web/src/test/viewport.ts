type ChangeListener = (event: MediaQueryListEvent) => void;

interface MockMediaEntry {
  query: string;
  listeners: Set<ChangeListener>;
  mql: MediaQueryList;
}

let currentWidth = 1440;
const entries: MockMediaEntry[] = [];

function evaluateQuery(query: string, width: number): boolean {
  const parts = query.split(/\band\b/i).map((part) => part.trim());
  for (const part of parts) {
    const minMatch = part.match(/^\(\s*min-width\s*:\s*(\d+(?:\.\d+)?)px\s*\)$/i);
    if (minMatch) {
      if (width < Number.parseFloat(minMatch[1])) {
        return false;
      }
      continue;
    }
    const maxMatch = part.match(/^\(\s*max-width\s*:\s*(\d+(?:\.\d+)?)px\s*\)$/i);
    if (maxMatch) {
      if (width > Number.parseFloat(maxMatch[1])) {
        return false;
      }
      continue;
    }
    return false;
  }
  return parts.length > 0;
}

export function installMatchMediaMock(): void {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: (query: string): MediaQueryList => {
      const listeners = new Set<ChangeListener>();
      const mql: MediaQueryList = {
        media: query,
        get matches() {
          return evaluateQuery(query, currentWidth);
        },
        onchange: null,
        addEventListener: (_type: string, listener: EventListenerOrEventListenerObject | null) => {
          if (typeof listener === "function") {
            listeners.add(listener as ChangeListener);
          }
        },
        removeEventListener: (_type: string, listener: EventListenerOrEventListenerObject | null) => {
          if (typeof listener === "function") {
            listeners.delete(listener as ChangeListener);
          }
        },
        addListener: (listener: ((this: MediaQueryList, ev: MediaQueryListEvent) => unknown) | null) => {
          if (typeof listener === "function") {
            listeners.add(listener as ChangeListener);
          }
        },
        removeListener: (listener: ((this: MediaQueryList, ev: MediaQueryListEvent) => unknown) | null) => {
          if (typeof listener === "function") {
            listeners.delete(listener as ChangeListener);
          }
        },
        dispatchEvent: () => true,
      };
      entries.push({ query, listeners, mql });
      return mql;
    },
  });
}

export function setViewportWidth(width: number): void {
  const prevWidth = currentWidth;
  currentWidth = width;
  for (const entry of entries) {
    const before = evaluateQuery(entry.query, prevWidth);
    const after = evaluateQuery(entry.query, width);
    if (before !== after) {
      const event = { matches: after, media: entry.query } as MediaQueryListEvent;
      for (const listener of entry.listeners) {
        listener(event);
      }
    }
  }
}

export function resetViewportWidth(): void {
  currentWidth = 1440;
  entries.length = 0;
}
