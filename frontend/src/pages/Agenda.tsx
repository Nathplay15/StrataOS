import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CalendarDays, Contact as ContactIcon, Settings as Cog, Smartphone } from "lucide-react";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { tr } from "../lib/i18n";
import type { AgendaInfo } from "../lib/agenda";
import type { Me } from "../lib/types";
import { Button, Empty, ErrorBox, Modal, PageHeader, Spinner, Switch, Tabs } from "../components/ui";
import { CalendarPane } from "./agenda/CalendarPane";
import { ContactsPane } from "./agenda/ContactsPane";
import { SyncPane } from "./agenda/SyncPane";

type Tab = "agenda" | "contacts" | "sync";

const tabOfHash = (): Tab => {
  const h = location.hash.replace("#", "");
  return h === "contacts" || h === "sync" ? h : "agenda";
};

/** Agenda & Contacts: the family's calendars and the contacts of the
 * account, kept on the NAS and synchronised with phones (CalDAV/CardDAV). */
export default function AgendaPage({ me }: { me: Me }) {
  const admin = me.role === "admin";
  const [tab, setTab] = useState<Tab>(tabOfHash);
  const [settings, setSettings] = useState(false);
  const info = useQuery({ queryKey: ["agenda"], queryFn: () => api.get<AgendaInfo>("/api/agenda") });
  useEffect(() => {
    const on = () => setTab(tabOfHash());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const choose = (t: Tab) => {
    setTab(t);
    history.replaceState(null, "", t === "agenda" ? location.pathname : `#${t}`);
  };
  const toggle = useAction((enabled: boolean) => api.put("/api/agenda/settings", { enabled }), { success: tr("Saved") });

  const header = (
    <PageHeader
      title={tr("Agenda")}
      subtitle={tr("Your calendars and contacts, kept on the NAS and on your phones.")}
      icon={<CalendarDays size={20} />}
      actions={admin ? <Button icon={<Cog size={15} />} onClick={() => setSettings(true)}>{tr("Settings")}</Button> : undefined}
    />
  );
  const settingsModal = (
    <Modal open={settings} onClose={() => setSettings(false)} title={tr("Agenda settings")} footer={<Button onClick={() => setSettings(false)}>{tr("Close")}</Button>}>
      <Switch
        checked={info.data?.enabled ?? true}
        onChange={(v) => toggle.mutate(v)}
        label={tr("Agenda & Contacts app")}
        hint={tr("When it is off, the accounts no longer see the app. Calendars already on phones keep syncing while CalDAV / CardDAV is on in File services.")}
      />
    </Modal>
  );

  if (info.isLoading) return <>{header}<Spinner /></>;
  if (info.error) return <>{header}<ErrorBox error={info.error} /></>;
  const data = info.data!;
  if (!data.enabled) {
    return (
      <>
        {header}
        {settingsModal}
        <Empty
          icon={<CalendarDays size={22} />}
          title={tr("The Agenda app is turned off")}
          text={admin ? tr("Turn it on to give every account a calendar, a shared family calendar and an address book.") : tr("An administrator of the NAS can turn it on.")}
          action={admin ? <Button variant="primary" loading={toggle.isPending} onClick={() => toggle.mutate(true)}>{tr("Turn on")}</Button> : undefined}
        />
      </>
    );
  }
  return (
    <>
      {header}
      {settingsModal}
      <Tabs<Tab>
        value={tab}
        onChange={choose}
        tabs={[
          { id: "agenda", label: <span className="flex items-center gap-1.5"><CalendarDays size={14} />{tr("Agenda")}</span> },
          { id: "contacts", label: <span className="flex items-center gap-1.5"><ContactIcon size={14} />{tr("Contacts")}</span> },
          { id: "sync", label: <span className="flex items-center gap-1.5"><Smartphone size={14} />{tr("Sync with my phone")}</span> },
        ]}
      />
      {tab === "agenda" && <CalendarPane me={me} calendars={data.calendars} onSync={() => choose("sync")} />}
      {tab === "contacts" && <ContactsPane />}
      {tab === "sync" && <SyncPane me={me} calDAV={data.calDAV} />}
    </>
  );
}
