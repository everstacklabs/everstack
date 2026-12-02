import { create } from "zustand";
import { Plus, Search, ui } from "@everstack/ui";

const { Button, InputWithIcon } = ui;

/**
 * Bridge between the app top bar and ApiKeysPage. Both apps render the page
 * title, search and Create button in their own top bar, outside the page's
 * React tree, so the controls talk to the page through this store.
 */
type ApiKeysTopbarState = {
  search: string;
  /**
   * Set by Create and consumed by the page. A flag (not a counter) so a click
   * made while a lazy route is still loading opens the form once it mounts.
   */
  createPending: boolean;
  setSearch: (search: string) => void;
  requestCreate: () => void;
  takeCreateRequest: () => boolean;
};
export const useApiKeysTopbar = create<ApiKeysTopbarState>((set, get) => ({
  search: "",
  createPending: false,
  setSearch: (search) => set({ search }),
  requestCreate: () => set({ createPending: true }),
  takeCreateRequest: () => {
    const pending = get().createPending;
    if (pending) set({ createPending: false });
    return pending;
  },
}));

export function ApiKeysSearch() {
  const search = useApiKeysTopbar((s) => s.search);
  const setSearch = useApiKeysTopbar((s) => s.setSearch);
  return (
    <InputWithIcon
      type="text"
      aria-label="Search API keys"
      icon={<Search className="text-white/50 light:text-black/50" />}
      iconPosition="left"
      iconSize={16}
      placeholder="Search by name or key hint"
      value={search}
      onChange={(e) => setSearch(e.target.value)}
      className="w-60 bg-brand-main-800"
    />
  );
}

export function ApiKeysCreateButton() {
  const requestCreate = useApiKeysTopbar((s) => s.requestCreate);
  return (
    <Button
      variant="default"
      className="flex items-center gap-1 text-sm"
      onClick={requestCreate}
    >
      <Plus className="size-4" />
      Create API key
    </Button>
  );
}

/** Search plus Create, for top bars that take a single actions node. */
export function ApiKeysTopbarActions({ canManage }: { canManage: boolean }) {
  return (
    <div className="flex items-center gap-2">
      <ApiKeysSearch />
      {canManage && <ApiKeysCreateButton />}
    </div>
  );
}
