import { useEffect, useMemo, useState } from "react";
import { isAbort, type ApiClient } from "../api";
import { useI18n } from "../i18n";
import type { StartOptionsResponse } from "../types";
import { Banner, SelectMenu, type SelectOption } from "../ui";
import { formatActionError } from "./actionError";

export interface AgentLauncherFieldsProps {
  api: ApiClient;
  project: string;
  agent: string;
  launcher: string;
  onAgentChange: (value: string) => void;
  onLauncherChange: (value: string) => void;
  defaultAgent?: string;
  defaultLauncher?: string;
  disabled?: boolean;
  autoFocusAgent?: boolean;
}

export function AgentLauncherFields({
  api,
  project,
  agent,
  launcher,
  onAgentChange,
  onLauncherChange,
  defaultAgent = "",
  defaultLauncher = "",
  disabled = false,
  autoFocusAgent = false,
}: AgentLauncherFieldsProps) {
  const { t } = useI18n();
  const [options, setOptions] = useState<StartOptionsResponse>({ agents: [], launchers: [] });
  const [optionsError, setOptionsError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    setOptions({ agents: [], launchers: [] });
    setOptionsError("");
    api
      .startOptions(project, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) {
          setOptions({
            agents: Array.isArray(result.agents) ? result.agents : [],
            launchers: Array.isArray(result.launchers) ? result.launchers : [],
          });
        }
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted && !isAbort(failure)) {
          setOptionsError(formatActionError(failure, t));
        }
      });

    return () => controller.abort();
  }, [api, project, t]);

  const agentOptions = useMemo<SelectOption[]>(() => {
    const defaultLabel = defaultAgent !== "" ? t("web.start_default_with_value", defaultAgent) : t("web.start_default_option");
    const list: SelectOption[] = [{ value: "", label: defaultLabel }];
    const seen = new Set<string>([""]);
    for (const item of options.agents) {
      if (item.value === "" || seen.has(item.value)) {
        continue;
      }
      seen.add(item.value);
      list.push({ value: item.value, label: item.label || item.value });
    }
    return list;
  }, [defaultAgent, options.agents, t]);

  const launcherOptions = useMemo<SelectOption[]>(() => {
    const defaultLabel = defaultLauncher !== "" ? t("web.start_default_with_value", defaultLauncher) : t("web.start_default_option");
    const list: SelectOption[] = [{ value: "", label: defaultLabel }];
    const seen = new Set<string>([""]);
    for (const item of options.launchers) {
      if (item.value === "" || seen.has(item.value)) {
        continue;
      }
      seen.add(item.value);
      list.push({ value: item.value, label: item.label || item.value });
    }
    return list;
  }, [defaultLauncher, options.launchers, t]);

  return (
    <>
      {optionsError !== "" && <Banner tone="warning">{t("web.start_options_error", optionsError)}</Banner>}
      <SelectMenu
        label={t("web.field_agent")}
        value={agent}
        options={agentOptions}
        allowCustom
        customPlaceholder={t("web.start_custom_agent_placeholder")}
        autoFocusTarget={autoFocusAgent}
        disabled={disabled}
        onChange={(next) => onAgentChange(next.trim())}
      />
      <SelectMenu
        label={t("web.field_launcher")}
        value={launcher}
        options={launcherOptions}
        allowCustom
        customPlaceholder={t("web.start_custom_launcher_placeholder")}
        disabled={disabled}
        onChange={(next) => onLauncherChange(next.trim())}
      />
    </>
  );
}
