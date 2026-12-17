"use client";

import { useEffect, useState } from "react";
import { FileText } from "lucide-react";
import { SearchInput } from "@/components/ui/search-input";
import { SkeletonList } from "@/components/ui/skeleton";
import { Segment, SegmentedControl } from "@/components/ui/tabs";
import { fileSizeLabel, groupBotFiles, type BotFile, type BotFileFilter } from "@/lib/bot-files";
import { onPersonEvent } from "@/lib/person-events";

const FILTERS: { value: BotFileFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "media", label: "Media" },
  { value: "file", label: "Files" },
];

function FileRows({ title, files }: { title: string; files: BotFile[] }) {
  if (files.length === 0) return null;
  return (
    <section className="chat-panel-section" aria-label={title}>
      <h3 className="chat-panel-label">{title}</h3>
      <ul className="chat-panel-card chat-panel-rows">
        {files.map((file) => (
          <li key={file.href}>
            <a className="chat-panel-row chat-panel-file" href={file.href} download={file.name}>
              {file.kind === "media" ? (
                <img className="chat-panel-thumb" src={file.href} alt="" loading="lazy" />
              ) : (
                <FileText className="chat-panel-thumb is-icon" aria-hidden="true" strokeWidth={1.75} />
              )}
              <span className="chat-panel-copy">
                <span className="chat-panel-name">{file.name}</span>
                <span className="chat-panel-meta">
                  {file.from === "you" ? "From you" : "From the bot"} · {fileSizeLabel(file.sizeBytes)}
                </span>
              </span>
            </a>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function BotLibrary({ botId }: { botId: string }) {
  const [files, setFiles] = useState<BotFile[] | null>(null);
  const [more, setMore] = useState(false);
  const [failed, setFailed] = useState(false);
  const [filter, setFilter] = useState<BotFileFilter>("all");
  const [search, setSearch] = useState("");
  const [version, setVersion] = useState(0);
  const [now, setNow] = useState(0);

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/v1/bots/${botId}/files`, { cache: "no-store" })
      .then((res) => (res.ok ? res.json() : Promise.reject(res)))
      .then((data: { files: BotFile[]; more: boolean }) => {
        if (cancelled) return;
        setFiles(data.files);
        setMore(data.more);
        setNow(Date.now());
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [botId, version]);

  useEffect(
    () =>
      onPersonEvent((event) => {
        if (event.type === "resync" || (event.type === "run" && event.status !== "running")) setVersion((n) => n + 1);
      }),
    [],
  );

  if (failed) return <p className="bot-info-copy" role="alert">The files did not load. Open the chat again.</p>;
  if (files === null) return <SkeletonList rows={3} variant="row" label="Loading the files" />;
  if (files.length === 0) {
    return (
      <p className="bot-info-copy">
        No files yet. The files that the bot writes, the pictures that it takes of its work and the files that you
        attach show here.
      </p>
    );
  }
  const { recent, older } = groupBotFiles(files, filter, search, now);
  return (
    <>
      <SearchInput label="Search the files" placeholder="Search" value={search} onChange={(event) => setSearch(event.target.value)} />
      <SegmentedControl aria-label="Kind of file">
        {FILTERS.map((item) => (
          <Segment key={item.value} selected={filter === item.value} onClick={() => setFilter(item.value)}>
            {item.label}
          </Segment>
        ))}
      </SegmentedControl>
      {recent.length === 0 && older.length === 0 ? <p className="bot-info-copy">No file matches.</p> : null}
      <FileRows title="This week" files={recent} />
      <FileRows title="Older" files={older} />
      {more ? <p className="bot-info-copy">The list shows the newest 200 files.</p> : null}
    </>
  );
}
