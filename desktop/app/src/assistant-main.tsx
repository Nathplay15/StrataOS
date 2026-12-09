// The small assistant window (global shortcut, off until chosen in
// Settings): the NAS assistant of the last account shown, nothing else. A
// NAS path in an answer opens the Files page of the main window.
import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { emit } from "@tauri-apps/api/event";
import { Bot, ExternalLink } from "lucide-react";
import { Button, Notice, Spinner, UIProvider } from "@nas/components/ui";
import { AssistantChat } from "@nas/components/AssistantChat";
import { applyUIStyle, useUIStyleRoot } from "@nas/lib/uistyle";
import "./index.css";
import { agent } from "./lib/agent";
import { setAccount } from "./lib/nasapi";
import { initTexts, t } from "./lib/i18n";
import { applyTheme, lastAccount } from "./lib/prefs";
import type { AgentState } from "./lib/types";

applyTheme();
applyUIStyle();

const client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false, retry: 1 } } });

function Small() {
  useUIStyleRoot();
  const st = useQuery({ queryKey: ["agent-state"], queryFn: () => agent.get<AgentState>("/v1/state"), retry: true });
  const [ready, setReady] = useState(false);
  const paired = (st.data?.accounts ?? []).filter((a) => a.paired);
  const acc = paired.find((a) => a.id === lastAccount()) ?? paired[0];
  useEffect(() => {
    if (acc) {
      setAccount(acc.id);
      setReady(true);
    }
  }, [acc]);
  const main = (page: string, params?: Record<string, string>) => void emit("go", { page, params, account: acc?.id });
  if (st.isLoading) return <div className="p-6"><Spinner /></div>;
  if (!acc) return <div className="p-4"><Notice>{t("Pair this computer with a NAS first.")}</Notice></div>;
  if (!ready) return null;
  return (
    <div className="flex h-screen flex-col p-3">
      <AssistantChat
        header={(actions) => (
          <div className="mb-2 flex items-center gap-2">
            <span className="nav-tile tile-icon tile-assistant"><Bot size={15} /></span>
            <span className="flex-1 truncate text-[14px] font-semibold">{acc.config.nasName || t("Assistant")}</span>
            {actions}
          </div>
        )}
        onOpen={(dir, file) => main("files", { path: dir, select: file?.path ?? "" })}
        setup={<Button variant="primary" icon={<ExternalLink size={14} />} onClick={() => main("assistant")}>{t("Set up")}</Button>}
      />
    </div>
  );
}

initTexts().then(() => {
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <UIProvider>
          <Small />
        </UIProvider>
      </QueryClientProvider>
    </StrictMode>,
  );
});
