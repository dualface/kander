import { useI18n } from "../i18n";

export function Markdown({ html, text }: { html?: string; text: string }) {
  const { t } = useI18n();
  if (html) {
    return <div className="prose" dangerouslySetInnerHTML={{ __html: html }} />;
  }
  if (text.trim() === "") {
    return <p className="muted">{t("web.doc_empty")}</p>;
  }
  return <pre className="plain-text">{text}</pre>;
}
