"use client";

import {
  File,
  FileArchive,
  FileAudio,
  FileCode,
  FileImage,
  FileJson,
  FileSpreadsheet,
  FileText,
  FileVideo,
  Presentation,
  type LucideIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { formatSavedShort } from "@/lib/hours-saved";
import type { RunArtifact, RunRecord } from "./work-types";
import { Tooltip } from "@/components/ui/tooltip";

function artifactHref(path: string): string {
  return `/api/v1/work/files/${path.replace(
    /^.*\/(runs|uploads|skills|memory)\//,
    "$1/",
  )}`;
}

const FILE_ICONS: Array<[LucideIcon, string[]]> = [
  [FileSpreadsheet, ["csv", "tsv", "xls", "xlsx", "ods"]],
  [FileJson, ["json", "jsonl", "ndjson"]],
  [FileText, ["txt", "md", "pdf", "doc", "docx", "rtf", "odt", "log"]],
  [Presentation, ["ppt", "pptx", "key", "odp"]],
  [FileImage, ["png", "jpg", "jpeg", "gif", "svg", "webp", "bmp", "heic"]],
  [FileCode, ["html", "htm", "js", "ts", "py", "sql", "sh", "xml", "yaml", "yml", "css"]],
  [FileArchive, ["zip", "gz", "tgz", "tar", "7z", "rar"]],
  [FileVideo, ["mp4", "mov", "webm", "avi", "mkv"]],
  [FileAudio, ["mp3", "wav", "m4a", "ogg", "flac"]],
];

function fileIcon(name: string): LucideIcon {
  const extension = name.split(".").pop()?.toLowerCase() ?? "";
  return FILE_ICONS.find(([, extensions]) => extensions.includes(extension))?.[0] ?? File;
}

export function AnswerRunFooter({
  run,
  sources,
  artifacts,
  followups,
  onFollowup,
  evidence = true,
}: {
  run: RunRecord | null;
  sources: string[];
  artifacts: RunArtifact[];
  followups: string[];
  onFollowup: (prompt: string) => void;
  /** A bot chat reads as a talk: it shows no evidence line and no time estimate. */
  evidence?: boolean;
}) {
  const saved =
    typeof run?.analysisMinutesSaved === "number" &&
    run.analysisMinutesSaved > 0
      ? formatSavedShort(run.analysisMinutesSaved)
      : null;
  const hasEvidence = evidence && (sources.length > 0 || saved);
  if (!hasEvidence && artifacts.length === 0 && followups.length === 0) return null;
  return (
    <footer className="work-answer-footer">
      {hasEvidence ? (
        <div className="work-answer-evidence">
          {sources.length > 0 ? (
            <div>
              <span>Evidence</span>
              <strong>{sources.join(" · ")}</strong>
            </div>
          ) : null}
          {saved ? (
            <Tooltip content={run?.analysisMinutesBasis ?? undefined}>
              <div>
                <span>Analysis avoided</span>
                <strong>{saved}</strong>
              </div>
            </Tooltip>
          ) : null}
        </div>
      ) : null}
      {artifacts.length > 0 ? (
        <Disclosure
          className="work-answer-files"
          title={artifacts.length === 1 ? "File" : "Files"}
          meta={artifacts.length}
        >
          <ul>
            {artifacts.map((artifact) => {
              const Icon = fileIcon(artifact.label);
              return (
                <li key={artifact.path}>
                  <a href={artifactHref(artifact.path)} download={artifact.label}>
                    <Icon aria-hidden="true" strokeWidth={1.8} />
                    {artifact.label}
                  </a>
                </li>
              );
            })}
          </ul>
        </Disclosure>
      ) : null}
      {followups.length > 0 ? (
        <div className="work-answer-followups">
          <span>Continue</span>
          <div>
            {followups.map((prompt) => (
              <Button
                key={prompt}
                size="sm"
                variant="ghost"
                onClick={() => onFollowup(prompt)}
              >
                {prompt}
                <span aria-hidden="true">↗</span>
              </Button>
            ))}
          </div>
        </div>
      ) : null}
    </footer>
  );
}
