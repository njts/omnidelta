import { useState, type FormEvent } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useNavigate } from "react-router";
import { useCreateWorkspace } from "../api/queries";

export function AddRepoDialog({ label = "Watch a repo", quiet = false }: { label?: string; quiet?: boolean }) {
  const [open, setOpen] = useState(false);
  const [repo, setRepo] = useState("");
  const create = useCreateWorkspace();
  const navigate = useNavigate();

  const submit = (e: FormEvent) => {
    e.preventDefault();
    create.mutate(repo, {
      onSuccess: (ws) => {
        setOpen(false);
        setRepo("");
        navigate(`/w/${ws.id}/stack`);
      },
    });
  };

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) create.reset();
      }}
    >
      <Dialog.Trigger asChild>
        <button type="button" className={quiet ? "btn-quiet" : "btn"}>
          {label}
        </button>
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content className="dialog">
          <Dialog.Title className="dialog-title">Watch a repo</Dialog.Title>
          <Dialog.Description className="dialog-text">
            Paste a GitHub URL or owner/repo. Omnidelta maps what the code depends on and watches each source.
          </Dialog.Description>
          <form className="dialog-form" onSubmit={submit}>
            <label htmlFor="repo-input">Repository</label>
            <input
              id="repo-input"
              name="repo"
              type="text"
              value={repo}
              onChange={(e) => setRepo(e.target.value)}
              placeholder="github.com/owner/repo"
              autoComplete="off"
              spellCheck={false}
              required
              aria-invalid={create.isError}
              aria-describedby={create.isError ? "repo-error" : undefined}
            />
            <p id="repo-error" className="error" role="alert">
              {create.isError ? create.error.message : ""}
            </p>
            <div className="dialog-actions">
              <Dialog.Close asChild>
                <button type="button" className="btn-quiet">
                  Cancel
                </button>
              </Dialog.Close>
              <button type="submit" className="btn" disabled={create.isPending}>
                {create.isPending ? "Adding…" : "Watch"}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
