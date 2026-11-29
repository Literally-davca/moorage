export type LockKey =
  | 'readOnly'
  | 'manageExternal'
  | 'containerTerminal'
  | 'terminal'
  | 'hostTerminal'
  | 'exec'
  | 'selfUpdate';

/**
 * Returns a human-readable tooltip explaining why a host security lock is active or locked,
 * matching what Moorage sees in its environment.
 */
export function lockTooltip(
  key: LockKey,
  envVar: string,
  enabled: boolean,
  reasons?: Record<string, string>,
  readOnly?: boolean,
): string {
  const reasonKey = key === 'containerTerminal' ? 'terminal' : key;
  const reason = reasons?.[reasonKey];

  if (key === 'readOnly') {
    if (reason === 'demo') return 'Locked because MOORAGE_DEMO=true';
    if (enabled || reason === 'enabled') return 'Read-only mode active (MOORAGE_READ_ONLY=true)';
    if (reason === 'false') return 'Writable (MOORAGE_READ_ONLY=false)';
    return 'Writable (MOORAGE_READ_ONLY is not set)';
  }

  if (reason === 'demo') {
    return 'Off because MOORAGE_DEMO=true';
  }
  if (reason === 'read_only' || (readOnly && key !== 'selfUpdate')) {
    return 'Off because MOORAGE_READ_ONLY=true';
  }
  if (reason === 'via_terminal') {
    return 'Enabled via MOORAGE_TERMINAL=true';
  }
  if (reason === 'default') {
    return `Enabled by default (${envVar})`;
  }
  if (enabled || reason === 'enabled') {
    return `Enabled (${envVar}=true)`;
  }
  if (reason === 'false') {
    return `Set to false in Moorage's environment (${envVar}=false)`;
  }
  if (reason === 'unset') {
    return `Not set in Moorage's environment (set ${envVar}=true)`;
  }
  return `Off (set ${envVar}=true in Moorage's environment)`;
}
