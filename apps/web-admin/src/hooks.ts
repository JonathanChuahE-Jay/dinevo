import { useCallback } from "react";
import { useLoad, useSession } from "@ros/ui";

/** Loads all merchants once so ids can be shown as names. */
export function useMerchantNames() {
  const { api } = useSession();
  const merchants = useLoad(() => api.adminMerchants(""), []);
  const name = useCallback((id: string) => merchants.data?.find((m) => m.id === id)?.name, [merchants.data]);
  return { name, label: (id?: string | null) => (id ? name(id) ?? id.slice(0, 8) : "—"), merchants };
}
