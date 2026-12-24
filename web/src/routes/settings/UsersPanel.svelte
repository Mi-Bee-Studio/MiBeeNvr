<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { Users, UserPlus, KeyRound, Trash2, ShieldCheck } from 'lucide-svelte';
  import {
    getMe,
    listUsers,
    createUser,
    updateUser,
    deleteUser,
    listCameras,
    listCameraGroups,
    type ManagedUser,
    type UserRole,
  } from '$lib/api';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';

  let users = $state<ManagedUser[]>([]);
  let me = $state<{ username: string; role: string } | null>(null);
  let loading = $state(true);
  let busy = $state(false);

  // Inline add-user form
  let showAdd = $state(false);
  let newUsername = $state('');
  let newPassword = $state('');
  let newRole = $state<UserRole>('viewer');
  let newCameras = $state('');
  let newGroups = $state('');

  // Camera/group whitelist editor (#63)
  let cameraOptions = $state<{ id: string; name: string }[]>([]);
  let groupOptions = $state<string[]>([]);
  let scopeTarget = $state<ManagedUser | null>(null);
  let scopeCameras = $state<string[]>([]);
  let scopeGroups = $state<string[]>([]);

  function parseList(raw: string): string[] {
    return raw.split(',').map((s) => s.trim()).filter(Boolean);
  }
  function toggle(list: string[], value: string): string[] {
    return list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
  }
  function openScope(u: ManagedUser) {
    scopeTarget = u;
    scopeCameras = [...(u.cameras ?? [])];
    scopeGroups = [...(u.groups ?? [])];
  }
  async function saveScope() {
    if (!scopeTarget) return;
    busy = true;
    try {
      await updateUser(scopeTarget.username, { cameras: scopeCameras, groups: scopeGroups });
      showToast(t('users.updated'), 'success');
      scopeTarget = null;
      await load();
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      busy = false;
    }
  }

  // Pending destructive actions
  let deleteTarget = $state<ManagedUser | null>(null);
  // Inline reset-password row
  let resetTarget = $state<ManagedUser | null>(null);
  let resetPassword = $state('');

  const roleLabels: Record<string, string> = $derived({
    admin: t('users.role.admin'),
    operator: t('users.role.operator'),
    viewer: t('users.role.viewer'),
  });

  async function load() {
    loading = true;
    try {
      const [list, identity, cams, groups] = await Promise.all([
        listUsers(),
        getMe().catch(() => null),
        listCameras().catch(() => []),
        listCameraGroups().catch(() => []),
      ]);
      users = list;
      me = identity;
      cameraOptions = cams.map((c) => ({ id: c.id, name: c.name || c.id }));
      groupOptions = groups;
    } catch (e) {
      showToast(String(e), 'error');
    } finally {
      loading = false;
    }
  }

  onMount(() => void load());

  async function submitAdd() {
    if (!newUsername.trim() || !newPassword) return;
    busy = true;
    try {
      await createUser(newUsername.trim(), newPassword, newRole, {
        cameras: parseList(newCameras),
        groups: parseList(newGroups),
      });
      showToast(t('users.created'), 'success');
      showAdd = false;
      newUsername = '';
      newPassword = '';
      newRole = 'viewer';
      newCameras = '';
      newGroups = '';
      await load();
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      busy = false;
    }
  }

  async function changeRole(u: ManagedUser, role: UserRole) {
    if (role === u.role) return;
    busy = true;
    try {
      await updateUser(u.username, { role });
      showToast(t('users.updated'), 'success');
      await load();
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
      await load(); // restore the select to the server truth
    } finally {
      busy = false;
    }
  }

  async function submitResetPassword() {
    if (!resetTarget || !resetPassword) return;
    busy = true;
    try {
      await updateUser(resetTarget.username, { password: resetPassword });
      showToast(t('users.passwordReset'), 'success');
      resetTarget = null;
      resetPassword = '';
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      busy = false;
    }
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    busy = true;
    try {
      await deleteUser(deleteTarget.username);
      showToast(t('users.deleted'), 'success');
      deleteTarget = null;
      await load();
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
      deleteTarget = null;
    } finally {
      busy = false;
    }
  }
</script>

<div class="card p-4 border th-border mb-4">
  <div class="flex items-center justify-between">
    <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
      <Users size={16} class="text-accent" />
      {t('users.title')}
    </h3>
    <button class="btn btn-sm btn-primary" onclick={() => (showAdd = !showAdd)}>
      <UserPlus size={14} /> {t('users.add')}
    </button>
  </div>
  <p class="text-xs th-text-muted mt-1">{t('users.hint')}</p>

  {#if showAdd}
    <form
      class="mt-3 p-3 border th-border rounded-lg space-y-2 text-sm"
      onsubmit={(e) => {
        e.preventDefault();
        void submitAdd();
      }}
    >
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
        <input
          class="input input-sm"
          placeholder={t('users.username')}
          bind:value={newUsername}
          required
          maxlength="64"
        />
        <input
          class="input input-sm"
          type="password"
          placeholder={t('users.password')}
          bind:value={newPassword}
          required
          minlength="8"
        />
        <select class="select select-sm" bind:value={newRole}>
          <option value="viewer">{roleLabels.viewer}</option>
          <option value="operator">{roleLabels.operator}</option>
          <option value="admin">{roleLabels.admin}</option>
        </select>
      </div>
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <input class="input input-sm" placeholder={t('users.scopeCameras') + ' (id, id)' } bind:value={newCameras} />
        <input class="input input-sm" placeholder={t('users.scopeGroups') + ' (name, name)'} bind:value={newGroups} />
      </div>
      <p class="text-xs th-text-muted">{t('users.scopeHint')}</p>
      <div class="flex gap-2 justify-end">
        <button type="button" class="btn btn-sm" onclick={() => (showAdd = false)}>
          {t('common.cancel')}
        </button>
        <button type="submit" class="btn btn-sm btn-primary" disabled={busy}>
          {t('users.create')}
        </button>
      </div>
    </form>
  {/if}

  {#if loading}
    <p class="text-sm th-text-muted mt-3">{t('common.loading')}</p>
  {:else}
    <div class="mt-3 overflow-x-auto">
      <table class="w-full text-sm">
        <thead>
          <tr class="text-left text-xs th-text-muted border-b th-border">
            <th class="py-2 pr-4">{t('users.username')}</th>
            <th class="py-2 pr-4">{t('users.roleLabel')}</th>
            <th class="py-2 pr-4 text-right">{t('users.actions')}</th>
          </tr>
        </thead>
        <tbody>
          {#each users as u (u.username)}
            <tr class="border-b th-border last:border-0">
              <td class="py-2 pr-4">
                {u.username}
                {#if me?.username === u.username}
                  <span class="ml-1 text-xs px-1.5 py-0.5 rounded th-bg-hover th-text-muted">
                    {t('users.you')}
                  </span>
                {/if}
              </td>
              <td class="py-2 pr-4">
                <select
                  class="select select-xs"
                  value={u.role}
                  disabled={busy}
                  onchange={(e) => void changeRole(u, (e.currentTarget as HTMLSelectElement).value as UserRole)}
                >
                  <option value="viewer">{roleLabels.viewer}</option>
                  <option value="operator">{roleLabels.operator}</option>
                  <option value="admin">{roleLabels.admin}</option>
                </select>
              </td>
              <td class="py-2 pr-4 text-right whitespace-nowrap">
                {#if u.role !== 'admin'}
                  <button
                    class="btn btn-xs"
                    title={t('users.scope')}
                    onclick={() => openScope(u)}
                  >
                    <ShieldCheck size={12} /> {t('users.scope')}
                  </button>
                {/if}
                <button
                  class="btn btn-xs"
                  title={t('users.resetPassword')}
                  onclick={() => {
                    resetTarget = u;
                    resetPassword = '';
                  }}
                >
                  <KeyRound size={12} /> {t('users.resetPassword')}
                </button>
                <button
                  class="btn btn-xs text-red-500"
                  disabled={me?.username === u.username}
                  title={me?.username === u.username ? t('users.cannotDeleteSelf') : t('common.delete')}
                  onclick={() => (deleteTarget = u)}
                >
                  <Trash2 size={12} />
                </button>
              </td>
            </tr>
            {#if scopeTarget?.username === u.username}
              <tr class="border-b th-border">
                <td colspan="3" class="py-2">
                  <div class="p-3 rounded border th-border space-y-2 text-xs">
                    <p class="th-text-muted">{t('users.scopeHint')}</p>
                    <div class="flex flex-wrap gap-3">
                      <label class="font-medium th-text-primary">{t('users.scopeCameras')}</label>
                      {#each cameraOptions as cam (cam.id)}
                        <label class="flex items-center gap-1 th-text-secondary">
                          <input
                            type="checkbox"
                            class="checkbox checkbox-xs"
                            checked={scopeCameras.includes(cam.id)}
                            onchange={() => (scopeCameras = toggle(scopeCameras, cam.id))}
                          />
                          {cam.name}
                        </label>
                      {/each}
                    </div>
                    <div class="flex flex-wrap gap-3">
                      <label class="font-medium th-text-primary">{t('users.scopeGroups')}</label>
                      {#each groupOptions as g (g)}
                        <label class="flex items-center gap-1 th-text-secondary">
                          <input
                            type="checkbox"
                            class="checkbox checkbox-xs"
                            checked={scopeGroups.includes(g)}
                            onchange={() => (scopeGroups = toggle(scopeGroups, g))}
                          />
                          {g}
                        </label>
                      {/each}
                    </div>
                    <div class="flex gap-2">
                      <button class="btn btn-sm btn-primary" disabled={busy} onclick={() => void saveScope()}>
                        {t('common.save')}
                      </button>
                      <button type="button" class="btn btn-sm" onclick={() => (scopeTarget = null)}>
                        {t('common.cancel')}
                      </button>
                    </div>
                  </div>
                </td>
              </tr>
            {/if}
            {#if resetTarget?.username === u.username}
              <tr class="border-b th-border">
                <td colspan="3" class="py-2">
                  <form
                    class="flex flex-wrap items-center gap-2"
                    onsubmit={(e) => {
                      e.preventDefault();
                      void submitResetPassword();
                    }}
                  >
                    <span class="text-xs th-text-muted">{t('users.newPasswordFor', { user: u.username })}</span>
                    <input
                      class="input input-sm w-56"
                      type="password"
                      bind:value={resetPassword}
                      required
                      minlength="8"
                      placeholder={t('users.password')}
                    />
                    <button type="submit" class="btn btn-sm btn-primary" disabled={busy}>
                      {t('common.save')}
                    </button>
                    <button type="button" class="btn btn-sm" onclick={() => (resetTarget = null)}>
                      {t('common.cancel')}
                    </button>
                  </form>
                </td>
              </tr>
            {/if}
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if deleteTarget}
  <ConfirmDialog
    title={t('users.deleteTitle')}
    message={t('users.deleteMessage', { user: deleteTarget.username })}
    variant="danger"
    loading={busy}
    onconfirm={() => void confirmDelete()}
    oncancel={() => (deleteTarget = null)}
  />
{/if}
