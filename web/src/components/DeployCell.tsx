import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import type { App, FlyStatus } from "../api/api.gen";
import { deployState } from "../lib/updates";
import { Status } from "./Status";

/**
 * Where an app runs on Fly.io and how its last deploy went, or the button
 * that puts it there. Deploying a new app is confirmed first: it creates a
 * Fly.io app, which Fly.io bills for.
 */
export function DeployCell({
  app,
  fly,
  busy,
  onDeploy,
}: {
  app: App;
  fly: FlyStatus;
  busy: boolean;
  onDeploy: (launch: boolean) => void;
}) {
  const [confirming, setConfirming] = useState(false);
  const ws = app.workspace;
  const d = deployState(app.deploy);
  if (ws?.flyApp) {
    const url = app.deploy?.url || `https://${ws.flyApp}.fly.dev`;
    return (
      <span className="deploy">
        <a href={url} target="_blank" rel="noreferrer" className="deploy-app">
          {ws.flyApp}
        </a>
        {d && <Status tone={d.tone}>{d.label}</Status>}
        {d?.tone === "failure" && !ws.reportOnly && (
          <button type="button" className="btn-link" onClick={() => onDeploy(false)} disabled={busy}>
            Deploy again
          </button>
        )}
      </span>
    );
  }
  if (app.deploy?.state === "running") {
    return <Status tone="working">{app.deploy.step || "Deploying"}</Status>;
  }
  if (app.deploy?.kind === "launch" && app.deploy.state === "failed") {
    return (
      <span className="deploy">
        <Status tone="failure">Deploy failed</Status>
        <button type="button" className="btn-link" onClick={() => setConfirming(true)} disabled={busy}>
          Try again
        </button>
      </span>
    );
  }
  if (!ws?.watching || ws.reportOnly || !fly.ready) {
    return <span className="deploy-none">Not on Fly.io</span>;
  }
  return (
    <>
      <button type="button" className="btn-quiet btn-small" onClick={() => setConfirming(true)} disabled={busy}>
        Deploy to Fly.io
      </button>
      {confirming && (
        <Dialog.Root open onOpenChange={(o) => !o && setConfirming(false)}>
          <Dialog.Portal>
            <Dialog.Overlay className="overlay" />
            <Dialog.Content className="dialog">
              <Dialog.Title className="dialog-title">Deploy {app.repo.name} to Fly.io?</Dialog.Title>
              <Dialog.Description className="dialog-text">
                Claude prepares the app for Fly.io in a pull request, and the tests run. Then Omnidelta creates a Fly.io app in your{" "}
                {fly.org} organization and deploys it. Fly.io bills for the machines it runs.
              </Dialog.Description>
              <div className="dialog-actions">
                <button
                  type="button"
                  className="btn"
                  onClick={() => {
                    setConfirming(false);
                    onDeploy(true);
                  }}
                >
                  Deploy to Fly.io
                </button>
                <Dialog.Close className="btn-quiet">Cancel</Dialog.Close>
              </div>
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </>
  );
}
