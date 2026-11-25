import { useState, type FormEvent } from "react";
import type { Label } from "../../api/api.gen";
import type { ItemKind, StackItem } from "../../api/model.gen";
import { useAddItem } from "../../api/queries";

const registries = ["npm", "PyPI", "Go", "Maven", "RubyGems", "crates.io", "NuGet", "Packagist"];

const examples: Record<ItemKind, string> = {
  runtime: "Ruby",
  service: "Twilio",
  platform: "Render",
  library: "left-pad",
  image: "postgres",
  action: "actions/cache",
};

/** Adds something the mapper missed. Added items are watched at once. */
export function AddItemForm({ workspaceId, kinds, onAdded }: { workspaceId: number; kinds: Label[]; onAdded: (it: StackItem) => void }) {
  const [kind, setKind] = useState<ItemKind>("service");
  const [registry, setRegistry] = useState("npm");
  const [name, setName] = useState("");
  const [version, setVersion] = useState("");
  const add = useAddItem(workspaceId);
  const library = kind === "library";

  const submit = (e: FormEvent) => {
    e.preventDefault();
    add.mutate(
      { kind, name, version, ecosystem: library ? registry : "" },
      {
        onSuccess: (it) => {
          setName("");
          setVersion("");
          onAdded(it);
        },
      },
    );
  };

  return (
    <form className="add-item" onSubmit={submit} aria-labelledby="add-item-title">
      <h2 id="add-item-title">Add what the mapper missed</h2>
      <div className="add-item-fields">
        <div className="field">
          <label htmlFor="add-kind">Kind</label>
          <select id="add-kind" value={kind} onChange={(e) => setKind(e.target.value as ItemKind)}>
            {kinds.map((k) => (
              <option key={k.key} value={k.key}>
                {k.one ?? k.label}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label htmlFor="add-registry">Registry</label>
          <select id="add-registry" value={library ? registry : ""} disabled={!library} onChange={(e) => setRegistry(e.target.value)}>
            {!library && <option value="">Not needed</option>}
            {registries.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label htmlFor="add-name">Name</label>
          <input
            id="add-name"
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={examples[kind]}
            autoComplete="off"
            spellCheck={false}
            required
            aria-invalid={add.isError}
            aria-describedby={add.isError ? "add-item-error" : undefined}
          />
        </div>
        <div className="field">
          <label htmlFor="add-version">Version</label>
          <input
            id="add-version"
            type="text"
            value={version}
            onChange={(e) => setVersion(e.target.value)}
            placeholder="Optional"
            autoComplete="off"
            spellCheck={false}
          />
        </div>
        <button type="submit" className="btn-quiet" disabled={add.isPending}>
          {add.isPending ? "Adding…" : "Add"}
        </button>
      </div>
      <p id="add-item-error" className="error" role="alert">
        {add.isError ? add.error.message : ""}
      </p>
    </form>
  );
}
