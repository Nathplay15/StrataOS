// Adding several accounts at once from a CSV file (Users › Add › Import).
// The file is read in the browser; each valid row then goes to POST /api/users
// like an account created by hand, so the server applies its usual rules.

/** The login name rule of the server (accounts.nameRe). */
export const loginOK = (n: string) => /^[a-z_][a-z0-9_-]{0,31}$/.test(n);

/** The password rule of the server (accounts.ValidPassword). */
export const passwordOK = (p: string) => p.length >= 8 && !/[\n\r:]/.test(p);

export type ImportProblem = "login" | "password" | "duplicate" | "exists" | "group";

export interface ImportRow {
  /** Line in the file (1 = first line). */
  line: number;
  username: string;
  password: string;
  fullName: string;
  email: string;
  role: "admin" | "user";
  groups: string[];
  problems: ImportProblem[];
  /** The groups that do not exist on the NAS. */
  unknownGroups: string[];
}

/** The columns of the template, in order (also the order read when the file has no header line). */
export const IMPORT_COLUMNS = ["username", "password", "full name", "email", "role", "groups"] as const;

/** An example file to fill in. */
export const importTemplate = () => IMPORT_COLUMNS.join(",") + "\n" + 'marie,Change-Me-2026,Marie Dupont,marie@example.org,user,"family,photos"\n';

// Header names accepted for each column (lowercase, accents removed), in several languages.
const HEADERS: Record<(typeof IMPORT_COLUMNS)[number], string[]> = {
  username: ["username", "user", "login", "login name", "identifiant", "nom d'utilisateur", "utilisateur", "benutzername", "benutzer", "usuario", "nombre de usuario", "utente", "nome utente", "gebruikersnaam", "gebruiker", "utilizador", "usuario", "nome de utilizador", "用户名"],
  password: ["password", "mot de passe", "passwort", "kennwort", "contrasena", "password", "wachtwoord", "senha", "palavra-passe", "密码"],
  "full name": ["full name", "fullname", "name", "nom complet", "nom", "vollstandiger name", "name", "nombre completo", "nombre", "nome completo", "nome", "volledige naam", "naam", "姓名", "全名"],
  email: ["email", "e-mail", "mail", "courriel", "adresse e-mail", "correo", "correo electronico", "posta elettronica", "邮箱", "电子邮件"],
  role: ["role", "rôle", "rolle", "rol", "ruolo", "papel", "funcao", "角色"],
  groups: ["groups", "group", "groupes", "groupe", "gruppen", "gruppe", "grupos", "grupo", "gruppi", "gruppo", "groepen", "groep", "组", "用户组"],
};

const fold = (s: string) => s.normalize("NFD").replace(/[̀-ͯ]/g, "").trim().toLowerCase();

/** Splits CSV text into rows of cells: "," ";" or tab separated (the most
 *  frequent one on the first line), double quotes around cells that hold a
 *  separator, "" for a quote inside. Empty lines are dropped (their line
 *  numbers are kept). */
export function splitCSV(text: string): { line: number; cells: string[] }[] {
  const t = text.replace(/^﻿/, "");
  const first = t.split(/\r?\n/)[0] ?? "";
  const count = (c: string) => first.split(c).length - 1;
  const sep = [";", "\t", ","].reduce((best, c) => (count(c) > count(best) ? c : best), ",");
  const rows: { line: number; cells: string[] }[] = [];
  let cells: string[] = [], cell = "", quoted = false, line = 1, start = 1;
  const end = () => {
    cells.push(cell);
    if (cells.some((c) => c.trim() !== "")) rows.push({ line: start, cells });
    cells = []; cell = "";
  };
  for (let i = 0; i < t.length; i++) {
    const c = t[i];
    if (quoted) {
      if (c === '"' && t[i + 1] === '"') { cell += '"'; i++; }
      else if (c === '"') quoted = false;
      else { if (c === "\n") line++; cell += c; }
    } else if (c === '"' && cell.trim() === "") { cell = ""; quoted = true; }
    else if (c === sep) { cells.push(cell); cell = ""; }
    else if (c === "\n" || c === "\r") {
      if (c === "\r" && t[i + 1] === "\n") i++;
      end(); line++; start = line;
    } else cell += c;
  }
  end();
  return rows;
}

/** Reads the accounts of a CSV file and checks each row: login and password
 *  rules of the server (the password rules of the NAS when given), a login twice in the file, an account that already
 *  exists, a group that does not exist. A first line of column names
 *  (in any interface language) sets the column order; without one the
 *  template order is used. */
export function parseUserCSV(text: string, taken: string[], knownGroups: string[], passOK: (login: string, password: string) => boolean = (_, p) => passwordOK(p)): ImportRow[] {
  const rows = splitCSV(text);
  if (!rows.length) return [];
  let order: number[] = IMPORT_COLUMNS.map((_, i) => i);
  const head = rows[0].cells.map(fold);
  const isHeader = head.some((h) => HEADERS.username.includes(h)) && head.some((h) => HEADERS.password.includes(h));
  if (isHeader) {
    order = IMPORT_COLUMNS.map((col) => head.findIndex((h) => HEADERS[col].includes(h)));
    rows.shift();
  }
  const seen = new Map<string, number>();
  const out: ImportRow[] = rows.map(({ line, cells }) => {
    const get = (i: number) => (order[i] >= 0 ? (cells[order[i]] ?? "").trim() : "");
    const role = fold(get(4));
    const r: ImportRow = {
      line,
      username: get(0),
      password: order[1] >= 0 ? (cells[order[1]] ?? "") : "",
      fullName: get(2),
      email: get(3),
      role: ["admin", "administrator", "administrateur", "administrador", "amministratore", "beheerder", "管理员"].includes(role) ? "admin" : "user",
      groups: get(5).split(/[,;|]/).map((g) => g.trim().toLowerCase()).filter(Boolean),
      problems: [],
      unknownGroups: [],
    };
    seen.set(r.username, (seen.get(r.username) ?? 0) + 1);
    return r;
  });
  for (const r of out) {
    if (!loginOK(r.username)) r.problems.push("login");
    if (!passOK(r.username, r.password)) r.problems.push("password");
    if (r.username && (seen.get(r.username) ?? 0) > 1) r.problems.push("duplicate");
    if (taken.includes(r.username)) r.problems.push("exists");
    r.unknownGroups = r.groups.filter((g) => !knownGroups.includes(g));
    if (r.unknownGroups.length) r.problems.push("group");
  }
  return out;
}

/** A random password that is easy to read out (no 0/O, 1/l/I): four groups of four. */
export function generatePassword(rand: (n: number) => number = cryptoInt): string {
  const abc = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";
  const groups: string[] = [];
  for (let g = 0; g < 4; g++) {
    let s = "";
    for (let i = 0; i < 4; i++) s += abc[rand(abc.length)];
    groups.push(s);
  }
  return groups.join("-");
}

function cryptoInt(n: number): number {
  const a = new Uint32Array(1);
  // Rejection sampling: no bias towards the first characters.
  const lim = Math.floor(0x100000000 / n) * n;
  do crypto.getRandomValues(a); while (a[0] >= lim);
  return a[0] % n;
}
