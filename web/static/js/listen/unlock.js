// A dialog that asks for the encryption passphrase before playing.
import { h, form, field } from "../dom.js";
import * as keys from "../crypto/keys.js";

// askUnlock resolves true once the keys are unlocked, false if the person
// cancels or has no key yet.
export function askUnlock() {
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok) => { if (!done) { done = true; dlg.close(); dlg.remove(); resolve(ok); } };
    const dlg = h("dialog", { class: "dialog", "aria-labelledby": "unlock-title", onclose: () => finish(false) },
      h("h2", { id: "unlock-title" }, "Unlock to play"),
      h("p", { class: "muted" }, "Your music is encrypted for you. Enter your encryption passphrase; it stays on this device."),
      form([field("Passphrase", { name: "pass", type: "password", required: true, autocomplete: "current-password", autofocus: true })],
        "Unlock", async ({ pass }) => {
          await keys.unlock(pass);
          finish(true);
        }, { extra: h("button", { class: "btn secondary", type: "button", onclick: () => finish(false) }, "Cancel") }));
    document.body.append(dlg);
    dlg.showModal();
  });
}
