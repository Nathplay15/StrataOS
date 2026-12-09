import { useNavigate } from "react-router-dom";
import { Bot } from "lucide-react";
import { PageHeader } from "../components/ui";
import { AssistantChat } from "../components/AssistantChat";
import { tr } from "../lib/i18n";
import { postIntent, revealElement } from "../lib/intent";
import { AppLink } from "../components/AppLink";

/** The Assistant page of the web interface (the conversation itself is
 * AssistantChat, shared with the desktop app). */
export default function Assistant() {
  const nav = useNavigate();
  return (
    <AssistantChat
      header={(actions) => <PageHeader title={tr("Assistant")} subtitle={tr("Ask anything about your NAS")} icon={<Bot size={20} />} actions={actions} />}
      onOpen={(dir, file) => {
        nav("/files");
        postIntent({ page: "files", dir, file: file ? { ...file, dir: false, size: 0, mode: "", modTime: "", link: false } : undefined });
      }}
      setup={<span onClick={() => revealElement("settings-assistant")}><AppLink to="/system/settings" className="btn inline-flex items-center rounded-[9px] bg-accent px-3.5 py-2 text-[13.5px] font-medium text-white">{tr("Set up")}</AppLink></span>}
    />
  );
}
