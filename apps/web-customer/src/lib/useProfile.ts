import { useSyncExternalStore } from "react";
import { createProfileStore, type Profile } from "./profile";

const storage = typeof localStorage === "undefined" ? null : localStorage;
export const profileStore = createProfileStore(storage);

export function useProfile(): [Profile, (fn: (p: Profile) => Profile) => void] {
  const p = useSyncExternalStore(profileStore.subscribe, profileStore.get);
  return [p, profileStore.update];
}
