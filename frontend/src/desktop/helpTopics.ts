// The place of the user guide (docs/GUIDE.md, GUIDE.fr.md) that the "?" of a
// window opens: a chapter, or a sub-heading of it. Help (pages/Help.tsx)
// scrolls to "section-N" (chapter N, same number in both guides) or to the
// id of a heading, "help-" + its text simplified, which differs by language:
// so a sub-heading is given in English and in French.
// helpTopics.test.ts checks every entry against both guides.

export interface HelpTopic {
  chapter: number;
  /** A "### " heading of that chapter: [English, French]. */
  heading?: [string, string];
}

const t = (chapter: number, en?: string, fr?: string): HelpTopic => (en && fr ? { chapter, heading: [en, fr] } : { chapter });

/** By app id, or "app/section" for one section of a suite (which wins). */
export const HELP_TOPICS: Record<string, HelpTopic> = {
  overview: t(2),
  downloads: t(27),
  assistant: t(26),
  myvpn: t(13),
  passwords: t(14, "Family password vault (Bitwarden)", "Coffre de mots de passe familial (Bitwarden)"),
  files: t(6),
  links: t(6),
  photos: t(7),
  albums: t(7),
  media: t(8),
  surveillance: t(16),
  vms: t(15),
  fleet: t(25, "Watched NAS", "NAS surveillés"),
  monitor: t(19),
  logs: t(19),
  terminal: t(21),
  backup: t(9),
  migration: t(2, "Coming from another NAS (Synology, QNAP, UGREEN…)", "Venir d'un autre NAS (Synology, QNAP, UGREEN…)"),
  cloudsync: t(9, "Microsoft 365 and Google accounts", "Comptes Microsoft 365 et Google"),
  cloudmounts: t(6),
  tiering: t(4, "Cloud tiering (old files to the cloud)", "Hiérarchisation vers le cloud (vieux fichiers dans le cloud)"),
  appcenter: t(14),
  docker: t(14, "Docker stacks and containers, advanced", "Stacks et conteneurs Docker, mode avancé"),
  "docker/overview": t(14, "Docker overview and projects", "Vue d'ensemble de Docker et projets"),
  "docker/containers": t(14, "Docker overview and projects", "Vue d'ensemble de Docker et projets"),
  storage: t(3),
  "storage/disks": t(3, "Replacing a disk", "Remplacer un disque"),
  "storage/analyzer": t(4),
  "storage/duplicates": t(4),
  "storage/ceph": t(24),
  control: t(5),
  "control/shares": t(5),
  "control/users": t(5),
  "control/directory": t(5),
  "control/fileservices": t(6),
  "control/antivirus": t(12),
  "control/guard": t(12),
  "control/security": t(12),
  "control/parental": t(12),
  "control/remote": t(13),
  "control/network": t(17),
  "control/sso": t(14, "Single sign-on for your apps", "Connexion unique à vos applications"),
  "control/ha": t(18),
  "control/ups": t(17),
  "control/energy": t(17),
  "control/hardware": t(17),
  "control/services": t(17),
  "control/updates": t(20),
  "control/settings": t(10),
  "control/schedules": t(19),
  "control/routines": t(19),
  // Family and home apps.
  agenda: t(6, "Agenda and contacts", "Agenda et contacts"),
  emergency: t(6, "Emergency vault", "Coffre d'urgence"),
  notes: t(7, "Notes", "Notes"),
  lists: t(7, "Lists and household tasks", "Listes et tâches de la maison"),
  budget: t(7, "Budget", "Budget"),
  journal: t(7, "Journal (memories)", "Journal (souvenirs)"),
  familytree: t(7, "Family tree (genealogy)", "Arbre généalogique"),
  papers: t(7, "My papers", "Mes papiers"),
  loans: t(7, "Loans (lent and borrowed)", "Prêts et emprunts"),
  upkeep: t(7, "Upkeep (house and car logbook)", "Entretien (carnet d'entretien maison et voiture)"),
  kitty: t(7, "Kitty (shared expenses)", "Cagnotte (dépenses partagées)"),
  pets: t(7, "Pets", "Animaux"),
  parcels: t(7, "Parcels (tracking)", "Suivi des colis"),
  garden: t(7, "Plants and garden", "Plantes et jardin"),
  chat: t(7, "Family chat", "Messagerie familiale"),
  library: t(7, "Home library", "Bibliothèque de la maison"),
  dashboard: t(7, "Family dashboard (TV and wall tablet)", "Tableau de bord familial (télé et tablette murale)"),
  school: t(7, "Homework and school", "Devoirs et école"),
  recipes: t(14, "Family recipes", "Recettes de famille"),
  meals: t(14, "Meal planning", "Planning des repas"),
  warranty: t(14, "Warranties and invoices (home inventory)", "Garanties et factures (inventaire de la maison)"),
  guests: t(14, "Guests and babysitter", "Invités et babysitter"),
  health: t(14, "Health record (family health booklet)", "Carnet de santé familial"),
  subscriptions: t(14, "Subscriptions", "Abonnements"),
  news: t(14, "News (RSS feeds)", "Actualités (flux RSS)"),
};

/** The id Help gives a heading (same rule as pages/Help.tsx). */
export const helpSlug = (s: string) => "help-" + s.toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

export function helpTopic(app: string, section?: string): HelpTopic | undefined {
  return (section && HELP_TOPICS[`${app}/${section}`]) || HELP_TOPICS[app];
}

/** The anchor of Help for this window, in the guide of this language
 *  (French has its own guide, the other languages read the English one);
 *  "" = the top of Help. */
export function helpAnchor(app: string, section: string | undefined, lang: string): string {
  const topic = helpTopic(app, section);
  if (!topic) return "";
  if (topic.heading) return helpSlug(topic.heading[lang === "fr" ? 1 : 0]);
  return `section-${topic.chapter}`;
}
