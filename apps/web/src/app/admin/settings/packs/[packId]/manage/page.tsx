"use client";

import { useEffect, useState } from "react";
import { useParams, useRouter } from "next/navigation";
import AdminOnly from "@/app/admin/AdminOnly";
import PackManagePage, { type PackControls } from "../../PackManagePage";

type Declared = { name: string; page: NonNullable<PackControls["page"]> };

function PackManageGate() {
  const router = useRouter();
  const { packId = "" } = useParams<{ packId: string }>();
  const [declared, setDeclared] = useState<Declared | null>(null);

  useEffect(() => {
    let cancelled = false;
    const base = `/api/v1/admin/packs/${encodeURIComponent(packId)}`;
    const read = async <T,>(path: string): Promise<T | null> => {
      const res = await fetch(path, { cache: "no-store" }).catch(() => null);
      if (!res?.ok) return null;
      return (await res.json().catch(() => null)) as T | null;
    };
    void (async () => {
      const status = await read<{ status?: string; configuration?: { required?: boolean } }>(`${base}/status`);
      const controls = status?.status === "installed" && !status.configuration?.required
        ? await read<PackControls>(`${base}/controls`)
        : null;
      if (cancelled) return;
      if (!controls?.page) {
        router.replace(`/admin/settings/packs?pack=${encodeURIComponent(packId)}`);
        return;
      }
      setDeclared({ name: controls.pack.name, page: controls.page });
    })();
    return () => {
      cancelled = true;
    };
  }, [packId, router]);

  if (!declared) return null;
  return <PackManagePage key={packId} packId={packId} packName={declared.name} page={declared.page} />;
}

export default function PackManageRoute() {
  return (
    <AdminOnly>
      <PackManageGate />
    </AdminOnly>
  );
}
