import { lazy } from "react";
import { TimeMachineCard } from "../system/TimeMachine";
import { useSources, volumesOf } from "./shared";

// Backup › Computers: the PCs and Macs that back up with the StrataOS app
// (their plans and restores), and the Macs using Time Machine.

const ComputersList = lazy(() => import("../system/Computers"));

export default function Computers() {
  const sources = useSources();
  return (
    <div>
      <ComputersList />
      <TimeMachineCard volumes={volumesOf(sources.data)} />
    </div>
  );
}
