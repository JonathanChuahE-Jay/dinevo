/**
 * One idempotency id per user ACTION ATTEMPT. The same id is reused when the user retries the same
 * action (e.g. after a network error) so the server never charges twice; changing what is being bought
 * (different signature) or finishing successfully starts a new attempt.
 */
export interface Attempt {
  idFor(signature: string): string;
  reset(): void;
}

export function createAttempt(gen: () => string): Attempt {
  let sig: string | null = null;
  let id = "";
  return {
    idFor(signature) {
      if (sig !== signature) { sig = signature; id = gen(); }
      return id;
    },
    reset() { sig = null; id = ""; },
  };
}
