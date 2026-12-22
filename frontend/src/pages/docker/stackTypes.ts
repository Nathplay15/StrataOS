// Types of the advanced stack API (backend: api/h_docker_stacks.go).
import type { Container, Stack } from "../../lib/types";

export type ComposeIssue = { file: "compose" | "env"; line?: number; message: string };
export type ValidateResult = { ok: boolean; issue: ComposeIssue | null };

export type StackSource = { type: "file" | "url" | "git"; url?: string; branch?: string; path?: string; autoPull?: string; commit?: string; pulled?: string; error?: string };
export type StackAutoUpdate = { cron: string; notifyOnly?: boolean; last?: string; result?: string };
export type StackDetail = Stack & {
  compose: string;
  env: string;
  dockerfile: string;
  containers: Container[];
  source?: StackSource;
  projectDir?: string;
  profiles: string[];
  autoUpdate?: StackAutoUpdate;
  webhook: boolean;
};

export type ServicePort = { host: number; container: number; protocol: string };
export type ServiceContainer = { id: string; name: string; state: string; status: string; health?: string };
export type StackService = { name: string; image: string; build: boolean; profiles: string[]; ports: ServicePort[]; containers: ServiceContainer[] };
export type StackServices = { services: StackService[]; profiles: string[]; active: string[]; error?: string };

export type HistoryEntry = { id: string; at: string; size: number };
export type HistoryVersion = { compose: string; env: string };

export type ForeignProject = { name: string; services: string[]; containers: number; running: number; workingDir?: string; files: string[]; readable: boolean; valid: boolean };

export type Registry = { id: string; server: string; username: string; createdAt: string };
export type DockerDevice = { path: string; kind: "gpu" | "gpu-render" | "nvidia" | "serial" | "usb" | "video" | "sound" };

export type PortMap = { host: number; container: number; protocol: string; hostIp: string };
export type VolumeMap = { source: string; target: string; readOnly: boolean };
export type HealthCheck = { test: string; interval: number; timeout: number; retries: number };
export type ContainerSpec = {
  name: string;
  image: string;
  ports: PortMap[];
  volumes: VolumeMap[];
  env: Record<string, string>;
  restart: string;
  network: string;
  command: string[];
  privileged: boolean;
  memoryMb: number;
  cpus: number;
  labels: Record<string, string>;
  devices: string[];
  capAdd: string[];
  capDrop: string[];
  user: string;
  hostname: string;
  dns: string[];
  timezone: string;
  logMaxSize: string;
  logMaxFiles: number;
  healthcheck?: HealthCheck;
};
export type ContainerSpecAnswer = { spec: ContainerSpec; stack: string };

/** Lowercase stack name rule of the server. */
export const stackNameOK = (n: string) => /^[a-z0-9][a-z0-9_-]{0,62}$/.test(n);
