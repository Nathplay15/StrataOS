// The NAS assistant in the app: the web interface's conversation
// (AssistantChat), its NAS paths opening the Files page of the app.
import { Bot } from "lucide-react";
import { AssistantChat } from "@nas/components/AssistantChat";
import { useNav } from "../lib/nav";
import { t } from "../lib/i18n";
import { PageHeader, WebButton } from "../components/kit";

export function AssistantPage() {
  const { go } = useNav();
  return (
    <div className="assistant-page flex h-[calc(100vh-48px)] min-h-[460px] flex-col">
      <AssistantChat
        header={(actions) => <PageHeader title={t("Assistant")} subtitle={t("Ask anything about your NAS")} icon={<Bot size={20} />} actions={actions} />}
        onOpen={(dir, file) => go("files", { path: dir, select: file?.path ?? "" })}
        setup={<WebButton path="/system/settings" variant="primary" label={t("Set up")} title={t("Settings")} />}
      />
    </div>
  );
}
