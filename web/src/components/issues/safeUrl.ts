export function safeExternalUrl(url: string | undefined | null): string | null {
  if (!url) {
    return null;
  }
  const trimmed = url.trim();
  if (trimmed === "") {
    return null;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      return parsed.toString();
    }
    return null;
  } catch {
    return null;
  }
}
