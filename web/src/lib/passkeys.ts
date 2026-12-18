import type { PasskeyCreationOptions, PasskeyRequestOptions } from './types'

/** A passkey sign-in, as the server reads it (base64url fields). */
export interface PasskeyAssertion {
  id: string
  client_data_json: string
  authenticator_data: string
  signature: string
}

/** Whether this browser can use passkeys at all. */
export function passkeysSupported(): boolean {
  return typeof window !== 'undefined' && typeof window.PublicKeyCredential === 'function' && !!navigator.credentials
}

export function toBase64Url(buffer: ArrayBuffer | ArrayBufferView): string {
  const bytes = buffer instanceof ArrayBuffer ? new Uint8Array(buffer) : new Uint8Array(buffer.buffer, buffer.byteOffset, buffer.byteLength)
  let binary = ''
  for (const b of bytes) binary += String.fromCharCode(b)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function fromBase64Url(value: string): Uint8Array<ArrayBuffer> {
  const base64 = value.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(value.length / 4) * 4, '=')
  const binary = atob(base64)
  const out = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i)
  return out
}

/** Asks the browser for a new passkey; null when the person cancels. */
export async function createPasskey(options: PasskeyCreationOptions): Promise<{ client_data_json: string; attestation_object: string } | null> {
  const credential = (await navigator.credentials.create({
    publicKey: {
      challenge: fromBase64Url(options.challenge),
      rp: { id: options.rp_id, name: 'Croncrow' },
      user: { id: fromBase64Url(options.user_id), name: options.user_name, displayName: options.user_name },
      pubKeyCredParams: options.algorithms.map((alg) => ({ type: 'public-key' as const, alg })),
      excludeCredentials: options.exclude_credentials.map((id) => ({ type: 'public-key' as const, id: fromBase64Url(id) })),
      authenticatorSelection: { userVerification: 'preferred', residentKey: 'discouraged' },
      attestation: 'none',
      timeout: options.timeout_ms,
    },
  })) as PublicKeyCredential | null
  if (!credential) return null
  const response = credential.response as AuthenticatorAttestationResponse
  return { client_data_json: toBase64Url(response.clientDataJSON), attestation_object: toBase64Url(response.attestationObject) }
}

/** Asks the browser to sign in with one of the account's passkeys; null when the person cancels. */
export async function getPasskey(options: PasskeyRequestOptions): Promise<PasskeyAssertion | null> {
  const credential = (await navigator.credentials.get({
    publicKey: {
      challenge: fromBase64Url(options.challenge),
      rpId: options.rp_id,
      allowCredentials: options.allow_credentials.map((id) => ({ type: 'public-key' as const, id: fromBase64Url(id) })),
      userVerification: 'preferred',
      timeout: options.timeout_ms,
    },
  })) as PublicKeyCredential | null
  if (!credential) return null
  const response = credential.response as AuthenticatorAssertionResponse
  return {
    id: toBase64Url(credential.rawId),
    client_data_json: toBase64Url(response.clientDataJSON),
    authenticator_data: toBase64Url(response.authenticatorData),
    signature: toBase64Url(response.signature),
  }
}

/** A cancelled or timed-out passkey prompt, which is not an error to show. */
export function passkeyCancelled(error: unknown): boolean {
  return error instanceof DOMException && (error.name === 'NotAllowedError' || error.name === 'AbortError')
}
