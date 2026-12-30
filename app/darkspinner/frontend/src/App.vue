<script setup>
import ConfigHelp from '@/components/ConfigHelp.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Checkbox } from '@/components/ui/checkbox'
import { Card } from '@/components/ui/card'
import { DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Progress } from '@/components/ui/progress'
import LauncherDialog from '@/components/LauncherDialog.vue'
import ModPage from '@/components/ModPage.vue'
import LaunchCrogenitorPicker from '@/components/LaunchCrogenitorPicker.vue'
import SporeConfiguration from '@/components/SporeConfiguration.vue'
import LuaPage from '@/components/LuaPage.vue'
import { GetLuaConsole } from './platform'
import ProfileSummary from '@/components/ProfileSummary.vue'
import RemoteConnection from '@/components/RemoteConnection.vue'
import RemoteControlPanel from '@/components/RemoteControlPanel.vue'
import { RefreshCw } from '@lucide/vue'
import { setLauncherLocale, translate } from './localization'
import { GetGameSkinAssets, GetSquadPortraits, SetLauncherSkin } from './platform'
import SkinScene from '@/components/SkinScene.vue'
import MissionTrack from '@/components/MissionTrack.vue'
import { remoteErrorText, remoteUsernameError, remotePasswordError } from './remote'
import { GetLauncherLanguageConfiguration, SetElevatedLaunchAllowed, SetLauncherLocale } from './platform'
import { campaignDetailFor, campaignLabelFor, profileCreateDate, profileLastPlayedDate, profileLastPlayedTime } from './profile'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { BrowserOpenURL, CancelPatch, CheckRemoteServers, ClipboardSetText, CompactSnapshots, CloseRunningGame, CloseRunningProfile, CreateProfile, DeleteModProfile, DeleteProfile, DeleteRemoteConnection, DeleteRemoteProfile, DiscardInterruptedMission, EventsOn, GetInstallationStatus, GetInterruptedMission, GetLongGamePath, GetLauncherAutomationConfiguration, GetLauncherIntegrationStatus, GetProfileAvatars, GetProfiles, GetRemoteProfiles, GetServerConfiguration, GetMatchmakingConfiguration, SetMatchmakingConfiguration, GetSquadSnapshot, GetStatus, GetWineRunnerConfiguration, HasDetachedGameInstances, IsProfileRunning, LaunchRemoteProfile, LoginRemoteProfile, OpenReportFolder, OpenSteamDemoInstall, Patch, Play, Quit, RefreshInstallationStatus, RegisterRemoteProfile, RelocateToGameRoot, RemoveLauncherIntegration, RepairLauncherIntegration, ResetModProfileDisplay, ResetProfileDisplay, RestartLauncher, ScanRemoteServers, ScanWineRunners, SendReport, SetAutoPatch, SetAutoPlay, SetIdentity, SetLocalServicesRequired, SetServerConfiguration, SetSkipCinematic, SetSkipIntro, SetWineRunner, StartDetachedGameInstance, UninstallDarkspinner } from './platform'

const status = ref({ state:'starting', message:'Starting DarkSpinner', identity:'', auth:'Starting', server:'Starting', patch:'Pending', game:'Checking', avatar:'Preparing', profile:'Starting', content:'Pending', identityError:'', authError:'', serverError:'', patchError:'', gameError:'', avatarError:'', profileError:'', contentError:'', lastRun:'', launcherNotice:'', version:'', buildChannel:'production', progress:0, patchProgress:0, avatarProgress:0, contentProgress:0, isAuthenticated:false, isAuthOnline:false, isServerOnline:false, isPatchComplete:false, isPatchActive:false, isGameReady:false, isAvatarReady:false, isProfileStoreReady:false, isContentReady:false, isPlayReady:false, isCinematicSkipped:false, isIntroSkipped:false, isLastRunFailure:false, isStartupBlocked:false })
const retainedProfileName = localStorage.getItem('darkspinner.selectedProfile') || localStorage.getItem('darkspinner.identity') || ''
const retainedLaunchKey = localStorage.getItem('darkspinner.launchProfile') || ''
const identity = ref(localStorage.getItem('darkspinner.identity') || '')
const selectedProfile = ref(retainedLaunchKey.startsWith('play:') ? retainedLaunchKey.slice(5) : retainedProfileName)
const newProfileName = ref('')
const maximumProfileNameLength = 20
const profiles = ref([])
const selectedProfileRecord = computed(() => profiles.value.find(candidate => candidate.loginName === selectedProfile.value))
const profileAvatars = ref([])
const selectedAvatarId = ref(1)
const isTutorialSkipped = ref(true)
const installation = ref({ isLocalReady:true, isSteamInstalled:false, isGameInstalled:false, canRelocate:false, message:'' })
const isInstallationLoaded = ref(false)
const isInstallationBusy = ref(false)
const isStartMenuShortcut = ref(true)
const isDesktopShortcut = ref(false)
const isSteamLaunch = ref(true)
const profilePendingDelete = ref(null)
const profilePendingDisplayReset = ref(null)
const remoteProfilePendingDelete = ref(null)
const interruptedMission = ref(null)
const isMissionChoiceBusy = ref(false)
const isProfileDeletionBusy = ref(false)
const isProfileDisplayResetBusy = ref(false)
const isRemoteDeletionBusy = ref(false)
const remoteDeletionError = ref('')
const remoteDeletionPassword = ref('')
const activePage = ref(retainedLaunchKey.startsWith('remote:') ? 'remote' : retainedLaunchKey.startsWith('mod:') ? 'mod' : 'play')
const isServiceSelectionReady = ref(false)
const luaConsole = ref({ isAvailable:false, isSelected:false })
const luaPage = ref(null)
const modPage = ref(null)
const isModPlayReady = ref(false)
const modProfiles = ref([])
const selectedModProfile = ref('')
const isModBusy = ref(false)
const launchPage = ref(activePage.value)
const remoteServers = ref([])
const remoteProfiles = ref([])
const remoteChecks = ref([])
const isRemoteChecking = ref(false)
let isRemoteCheckPending = false
let remoteCheckTimer = null
let remoteCheckDelay = null
let isRemoteViewDisposed = false
const remoteServerAddress = ref(retainedLaunchKey.startsWith('remote:')
  ? retainedLaunchKey.slice(7, retainedLaunchKey.lastIndexOf(':'))
  : localStorage.getItem('darkspinner.remoteServer') || '')
const remoteIdentity = ref(retainedLaunchKey.startsWith('remote:') ? retainedLaunchKey.slice(retainedLaunchKey.lastIndexOf(':') + 1) : '')
const remotePassword = ref('')
const controlPanel = ref(null)
const localControlPanel = ref(null)

const remotePanelMaintenance = ref(null)
const isRemoteUsernameTouched = ref(false)
const isRemotePasswordTouched = ref(false)
const remoteUsernameValidation = computed(() => isRemoteUsernameTouched.value ? remoteUsernameError(remoteIdentity.value) : '')
const remotePasswordValidation = computed(() => isRemotePasswordTouched.value
  ? remotePasswordError(remotePassword.value, !isRemoteRegistration.value && selectedRemoteProfile.value?.isPasswordRemembered) : '')
const isRemotePasswordRemembered = ref(true)
const isRemoteRegistration = ref(false)
const isRemoteBusy = ref(false)
const remoteMessage = ref('Enter a server address or ask for LAN suggestions.')
const serverConfiguration = ref({ port:42127, locale:'en-us', locales:[], snapshotMode:'auto' })
const configuredServerPort = ref(42127)
const configuredBindHost = ref('')
const configuredAdvertisedHost = ref('127.0.0.1')
const configuredLocale = ref('en-us')
const launcherLanguageConfiguration = ref({ locale:'en-us', locales:[] })
const configuredLauncherLocale = ref('en-us')
const isLauncherLanguageLoaded = ref(false)
const configuredSkin = ref('')
const suggestedSkin = computed(() => status.value.suggestedSkin || 'holiday')
const skinLabels = {
  suggested:'Server Suggested', default:'Darkspinner', game:'In-Game', mission:'Mission Select', classic:'Classic Launcher', holiday:'Classic Holiday',
  squad:'Squad Showcase', planetary:'Planetary', holographic:'Holographic', armory:'Armory', nemesis:'Nemesis', invasion:'Invasion', nebula:'Nebula',
}
const suggestedSkinLabel = computed(() => {
  const [theme, painting] = suggestedSkin.value.split('-')
  const label = translate(skinLabels[theme])
  return painting ? label + ' · ' + translate('Artwork {0}', [painting]) : label
})
const skinTheme = computed(() => configuredSkin.value.split('-')[0])
const appliedTheme = ref('default')
const isSquadSkin = computed(() => appliedTheme.value === 'squad')
const squadPortraits = ref([])
const featuredMember = ref(0)
const loadedSkins = new Map([['default', { count:0 }]])
const textureURLs = new Map()
const artworkCount = computed(() => loadedSkins.get(skinTheme.value)?.count || 0)
const isSkinBusy = ref(false)
const skinError = ref('')
const configuredSnapshotMode = ref('auto')
const configuredCampaignMatchmakingBotSize = ref('1')
const isMatchmakingConfigurationLoaded = ref(false)
const isConfiguredCampaignBotSquadMirroringEnabled = ref(true)
const systemWineRunner = 'system'
const wineRunnerConfiguration = ref({ isSupported:false, selectedPath:'', runners:[] })
const configuredWineRunner = ref(systemWineRunner)
const isWineRunnerBusy = ref(false)
const isServerConfigurationBusy = ref(false)
const isServerConfigurationLoaded = ref(false)
const isServerConfigurationReady = computed(() => status.value.isServerOnline && isServerConfigurationLoaded.value && !isServerConfigurationBusy.value)
let serverConfigurationGeneration = 0
const configTab = ref('general')
const serverConfigurationError = ref('')
const integrationStatus = ref({ isStartMenuInstalled:false, isDesktopInstalled:false, isSteamLaunchInstalled:false, isManagementSupported:false, error:'', message:'' })
const isManagementBusy = ref(false)
const isAdditionalLaunchBusy = ref(false)
const isShiftHeld = ref(false)
const isSelectedProfileRunning = ref(false)
const isDetachedClientDetected = ref(false)
const isClientStopBusy = ref(false)
const isUninstallConfirmOpen = ref(false)
const isRunningGameConfirmOpen = ref(false)
const longPathWarning = ref(null)
const isPathCheckBusy = ref(false)
const isPathAcceptedAlways = ref(false)
const isRunningGameConfirmBusy = ref(false)
const launcherNotice = ref('')
const isElevationPreferenceBusy = ref(false)
const elevationPreferenceError = ref('')
let isLauncherViewInitialized = false
const remoteLoginFailure = ref('')
const dismissedClientLoginFailureID = ref('')
const clientLoginFailure = computed(() => remoteLoginFailure.value || (status.value.clientLoginFailureId &&
  status.value.clientLoginFailureId !== dismissedClientLoginFailureID.value
  ? visibleLauncherText(status.value.clientLoginFailure) : ''))
function dismissClientLoginFailure() {
  remoteLoginFailure.value = ''
  dismissedClientLoginFailureID.value = status.value.clientLoginFailureId || ''
}
let dismissedLauncherNotice = ''
const isRemoteServerMenuOpen = ref(false)
const isProfileListLoaded = ref(false)
const isProfileCreationBusy = ref(false)
const isReportBusy = ref(false)
const isSnapshotCompactBusy = ref(false)
const isSnapshotCompactComplete = ref(false)
const isReportComposerOpen = ref(false)
const isSquadComposerOpen = ref(false)
const isSquadSnapshotBusy = ref(false)
const selectedSquadProfiles = ref([])
const squadSnapshot = ref(null)
const squadSnapshotMessage = ref('')
const squadSnapshotRequestGeneration = ref(0)
const reportActionsMenu = ref(null)
const reportTitle = ref('')
const reportResult = ref(null)
const reportShareMessage = ref('')
const dismissedAutomaticReportID = ref('')
const automaticClientReport = computed(() => {
  const report = status.value.automaticClientReport
  return report && report.launchId !== dismissedAutomaticReportID.value ? report : null
})
function dismissAutomaticClientReport() {
  dismissedAutomaticReportID.value = automaticClientReport.value?.launchId || ''
  dismissClientLoginFailure()
}
async function openAutomaticReportIssue() {
  const report = automaticClientReport.value
  if (!report) return
  const url = new URL('https://github.com/darkspinnet/darkspin/issues/new')
  url.searchParams.set('title', report.isCrash ? 'Client crash' : 'Client login failure')
  url.searchParams.set('body', `### What happened\n\n<!-- Describe what you were doing before the failure. -->\n\n### Failure\n${report.message}\n\n### Diagnostic archives\n${(report.result?.names || []).map(name => `- ${name}`).join('\n')}\n\nAttach every listed ZIP before submitting.`)
  try { await BrowserOpenURL(url.href) }
  catch (error) { recordError(error) }
}
const myReportsURL = 'https://github.com/darkspinnet/darkspin/issues?q=is%3Aissue%20author%3A%40me%20sort%3Aupdated-desc'
const reportIssueBody = computed(() => {
  const report = reportResult.value
  if (!report) return ''
  return `### What happened\n\n<!-- Describe what you were doing, what you expected, and what happened instead. -->\n\n### Darkspinner build\n${report.version || 'Unknown'}\n\n### Diagnostic archives\n${report.names.map(name => `- ${name}`).join('\n')}\n\nAttach all ${report.names.length} ZIP(s) from the bug folder before submitting this issue. Each ZIP is at most 25 MB.`
})
const reportIssueDraft = computed(() => {
  const report = reportResult.value
  if (!report) return { url:'', isLong:false }
  const url = new URL('https://github.com/darkspinnet/darkspin/issues/new')
  url.searchParams.set('title', Array.from(report.title).slice(0, 160).join(''))
  url.searchParams.set('body', reportIssueBody.value)
  const isLong = url.href.length > 7000
  if (isLong) url.searchParams.set('body', 'Paste the complete report copied by Darkspinner here, then attach all report ZIPs from the bug folder before submitting.')
  return { url:url.href, isLong }
})
const isChangelogOpen = ref(false)
const isCreditsOpen = ref(false)
const isChangelogLoading = ref(false)
const changelogText = ref('')
const changelogSegments = computed(() => {
  const segments = []
  const issueLinks = /\[#(\d+)\]\((https:\/\/github\.com\/darkspinnet\/darkspin\/issues\/\1)\)/g
  let offset = 0
  for (const match of changelogText.value.matchAll(issueLinks)) {
    if (match.index > offset) segments.push({ text: changelogText.value.slice(offset, match.index) })
    segments.push({ text: `#${match[1]}`, url: match[2] })
    offset = match.index + match[0].length
  }
  if (offset < changelogText.value.length) segments.push({ text: changelogText.value.slice(offset) })
  return segments
})
const changelogError = ref('')
const retainedAutoPatch = localStorage.getItem('darkspinner.autoPatch')
const isAutoPatchEnabled = ref(retainedAutoPatch === null || retainedAutoPatch === 'true')
const isAutoLaunchEnabled = ref(localStorage.getItem('darkspinner.autoLaunch') === 'true')
const isAutomationConfigurationLoaded = ref(false)
const isAutomationConfigurationBusy = ref(false)
const isPatchRequestBusy = ref(false)
const isPatchCancelRequested = ref(false)
const isLauncherFailureCopied = ref(false)
const hasAutoLaunchAttempted = ref(false)
const autoLaunchCountdown = ref(0)
const isGameLaunchedThisSession = ref(false)
const activeClientRoute = ref('')
let autoLaunchTimer = null
let autoLaunchKey = ''
let processStateTimer = null
let preparationProgressTimer = null
let isProcessStateRefreshing = false
const preparationProgressClock = ref(Date.now())
const contentPhaseStartedAt = ref(Date.now())
const contentPhaseEstimates = {
  'Preparing visual assets': { start:0, end:8.55, duration:5200 },
  'Checking prepared content': { start:8.55, end:8.56, duration:1 },
  'Validating installed content': { start:8.56, end:8.57, duration:1 },
  'Indexing content packages': { start:8.57, end:9.55, duration:595 },
  'Creating content database': { start:9.55, end:9.57, duration:8 },
  'Recording package inventory': { start:9.57, end:9.58, duration:1 },
  'Importing runtime resources': { start:9.58, end:11.16, duration:959 },
  'Indexing Lua content': { start:11.16, end:11.82, duration:404 },
  'Importing equipment models': { start:11.82, end:41.31, duration:17923 },
  'Importing equipment affixes': { start:41.31, end:49.88, duration:5209 },
  'Importing loot tuning': { start:49.88, end:57.72, duration:4765 },
  'Importing combat tuning': { start:57.72, end:57.76, duration:22 },
  'Importing levels and navigation': { start:57.76, end:68.59, duration:6582 },
  'Importing campaign chain': { start:68.59, end:68.61, duration:11 },
  'Importing crystal tuning': { start:68.61, end:73.00, duration:2669 },
  'Linking level scripts': { start:73.00, end:73.30, duration:180 },
  'Importing hero templates': { start:73.30, end:74.00, duration:428 },
  'Importing enemy attributes': { start:74.00, end:93.71, duration:11980 },
  'Importing object physics': { start:93.71, end:97.09, duration:2052 },
  'Importing localized text': { start:97.09, end:97.79, duration:428 },
  'Building content indexes': { start:97.79, end:98.50, duration:430 },
  'Verifying prepared content': { start:98.50, end:99.94, duration:875 },
  'Prepared content ready': { start:100, end:100, duration:1 },
}
const isBusy = computed(() => ['authorizing','patching','launching','running'].includes(status.value.state))
const isProfileActionDisabled = computed(() => isBusy.value || isDetachedClientDetected.value ||
  isSelectedProfileRunning.value || isProfileDeletionBusy.value ||
  isProfileDisplayResetBusy.value || isRemoteDeletionBusy.value)
const isPlayEnabled = computed(() => status.value.isPlayReady && !selectedProfileRecord.value?.isTutorialCompletionPending && !isBusy.value)
const isCreatingProfile = computed(() =>
  isInstallationLoaded.value && installation.value.isLocalReady &&
  isProfileListLoaded.value && status.value.isAvatarReady && profileAvatars.value.length > 0 &&
  (profiles.value.length === 0 || selectedProfile.value === '__create__'))
const isFirstRunOnboarding = computed(() => isProfileListLoaded.value && profiles.value.length === 0)
const isInstallationRequired = computed(() => isInstallationLoaded.value && !installation.value.isLocalReady && !luaConsole.value.isSelected)
const isIntegrationSelected = computed(() => isStartMenuShortcut.value || isDesktopShortcut.value || isSteamLaunch.value)
const isReportReady = computed(() => !!reportTitle.value.trim() && !isReportBusy.value)
const squadSnapshotJSON = computed(() => squadSnapshot.value ? JSON.stringify(squadSnapshot.value, null, 2) : '')
const squadCount = computed(() => (squadSnapshot.value?.crogenitors || []).reduce((count, crogenitor) => count + (crogenitor.squads?.length || 0), 0))
const squadSnapshotByteLength = computed(() => new TextEncoder().encode(squadSnapshotJSON.value).byteLength)
const isSquadSnapshotLarge = computed(() => squadSnapshotByteLength.value > 60000)
const isSquadSnapshotReady = computed(() => !!squadSnapshotJSON.value && !isSquadSnapshotBusy.value)
const isNewProfileNameValid = computed(() => {
  const name = newProfileName.value.trim()
  return /^[A-Za-z0-9]{1,20}$/.test(name)
})
const verificationStage = computed(() => {
  const stages = [
    { detail:status.value.profile, progress:0, ready:status.value.isProfileStoreReady, error:status.value.profileError },
    { detail:status.value.avatar, progress:status.value.avatarProgress, ready:status.value.isAvatarReady, error:status.value.avatarError },
    { detail:status.value.content, progress:status.value.contentProgress, ready:status.value.isContentReady, error:status.value.contentError },
    { detail:status.value.patch, progress:status.value.patchProgress, ready:status.value.isPatchComplete, error:status.value.patchError },
    { detail:status.value.game, progress:0, ready:status.value.isGameReady, error:status.value.gameError },
  ]
  return stages.find(stage => stage.error) || stages.find(stage => !stage.ready) || { detail:'Complete', progress:100, ready:true, error:'' }
})
const statusRows = computed(() => [
  { label:'Verify', ...verificationStage.value },
  ...(launchPage.value !== 'remote' || status.value.isServerOnline ? [
    { label:'Auth', detail:status.value.auth, ready:status.value.isAuthOnline, error:status.value.authError },
    { label:'Server', detail:status.value.server, ready:status.value.isServerOnline, error:status.value.serverError },
  ] : []),
])
const readySystemCount = computed(() => statusRows.value.filter(row => row.ready).length)
const systemCount = computed(() => statusRows.value.length)
const estimatedContentProgress = computed(() => {
  if (status.value.isContentReady) return 100
  const estimate = contentPhaseEstimates[status.value.content]
  if (!estimate) return Math.max(0, Math.min(100, status.value.contentProgress || 0))
  const elapsed = Math.max(0, preparationProgressClock.value - contentPhaseStartedAt.value)
  const fraction = Math.min(.98, elapsed / estimate.duration)
  return estimate.start + (estimate.end - estimate.start) * fraction
})
const launcherProgressFailureLabel = computed(() => {
  const failedSystem = statusRows.value.find(row => row.error)
  if (failedSystem) return `${failedSystem.label} failed`
  if (status.value.state === 'error') return 'Preparation failed'
  return ''
})
const isLauncherUpdateActive = computed(() =>
  ['Downloading launcher update', 'Restarting with update'].includes(status.value.patch))
const launcherProgress = computed(() => {
  if (launcherProgressFailureLabel.value || isLauncherUpdateActive.value) return 0
  if (statusRows.value.every(row => row.ready)) return 100
  const contentProgress = status.value.isContentReady ? 100 : estimatedContentProgress.value
  // A silent update check has no measurable work and must not hold content progress at zero.
  const patchProgress = status.value.isPatchComplete || status.value.patch === 'Pending'
    ? 100 : Math.max(0, status.value.patchProgress || 0)
  return Math.max(0, Math.min(97, Math.min(contentProgress, patchProgress) * .97))
})
const isLauncherProgressIndeterminate = computed(() =>
  isLauncherUpdateActive.value && !launcherProgressFailureLabel.value)
const launcherProgressLabel = computed(() => {
  if (launcherProgressFailureLabel.value) return launcherProgressFailureLabel.value
  if (isLauncherUpdateActive.value) return status.value.patch
  const pendingSystem = statusRows.value.find(row => !row.ready)
  if (pendingSystem) return visibleLauncherText(pendingSystem.detail || `${pendingSystem.label} pending`)
  if (status.value.state === 'launching') return visibleLauncherText(status.value.message || 'Launching game')
  if (status.value.state === 'running') return 'Client active'
  if (isGameLaunchedThisSession.value && status.value.lastRun) return visibleLauncherText(status.value.lastRun)
  return visibleLauncherText(status.value.message || 'Ready')
})
const launcherFailure = computed(() => {
  const failedSystem = statusRows.value.find(row => row.error)
  if (failedSystem) return `${failedSystem.label}: ${failedSystem.error}`
  if (status.value.state === 'error') return status.value.message || 'Darkspinner could not finish preparing.'
  return ''
})
const launcherHelpURL = computed(() => status.value.state === 'error' &&
  launcherFailure.value === status.value.lastRun ? status.value.launchHelpUrl || '' : '')
watch(() => status.value.isLaunchHelpRequested && launcherHelpURL.value, url => {
  if (url) void openLaunchHelp()
})
async function openLaunchHelp() {
  if (!launcherHelpURL.value) return
  try { await BrowserOpenURL(launcherHelpURL.value) }
  catch (error) { console.error('Unable to open Fang support guide', error) }
}
const isPreparationActive = computed(() => !launcherProgressFailureLabel.value &&
  !statusRows.value.every(row => row.ready) &&
  // An available update leaves verification pending after initialization finishes.
  !['ready', 'cancelled', 'error', 'installation-required'].includes(status.value.state))
const isPatchBusy = computed(() => isPatchRequestBusy.value || status.value.isPatchActive || isPreparationActive.value)
const isAutoLaunchCounting = computed(() => autoLaunchCountdown.value > 0)
const isActiveProfileRunning = computed(() => activePage.value === 'play' && isSelectedProfileRunning.value)
const activeInterruptedMission = computed(() => activePage.value === 'play' ? interruptedMission.value : null)
const isHeaderPlayEnabled = computed(() => activePage.value === 'remote'
    ? isRemoteFormReady.value && isRemoteConnectionReady.value && !isRemoteBusy.value && !isBusy.value &&
      (isRemoteRegistration.value || (status.value.isPatchComplete && status.value.isGameReady))
  : !isActiveProfileRunning.value && isPlayEnabled.value && !isMissionChoiceBusy.value)
const isAdditionalLaunchReady = computed(() => activePage.value === 'play' && !!selectedProfileRecord.value &&
  !selectedProfileRecord.value.isTutorialCompletionPending && !isSelectedProfileRunning.value &&
  status.value.isAuthOnline && status.value.isServerOnline && status.value.isPatchComplete && status.value.isGameReady &&
  !['authorizing', 'patching', 'launching'].includes(status.value.state) && !isAdditionalLaunchBusy.value && !isMissionChoiceBusy.value)
const isActiveRouteRunning = computed(() => status.value.state === 'running' && activeClientRoute.value === activePage.value)
const isAttachedKillVisible = computed(() => ['play', 'remote', 'mod'].includes(activePage.value) && isActiveRouteRunning.value)
const dockPlayLabel = computed(() => {
  if (activePage.value === 'play' && isShiftHeld.value) return isAdditionalLaunchBusy.value ? 'STARTING INSTANCE…' : 'PLAY ANOTHER INSTANCE'
  if (isAutoLaunchCounting.value) return `PLAY IN ${autoLaunchCountdown.value} · CANCEL`
  if (isActiveRouteRunning.value) return 'RUNNING'
  if (isActiveProfileRunning.value) return 'RUNNING'
  if (activeInterruptedMission.value) return 'CONTINUE'
  if (activePage.value === 'remote') {
    if (isRemoteRegistration.value) return isRemoteBusy.value ? 'REGISTERING...' : 'REGISTER'
    if (isRemoteBusy.value || status.value.state === 'launching') return 'STARTING...'
    return 'PLAY REMOTE'
  }
  return 'PLAY'
})
const dockPlayTitle = computed(() => activePage.value === 'play' && isShiftHeld.value
  ? 'Start another game instance for the selected local Crogenitor'
  : activePage.value === 'config'
  ? 'Play is unavailable while editing configuration.'
  : isAutoLaunchCounting.value
    ? 'Cancel automatic launch'
    : activePage.value === 'remote'
    ? isRemoteRegistration.value
      ? 'Register this Crogenitor on the selected remote server'
      : !isRemoteConnectionReady.value ? remoteConnectionReason.value : 'Launch the selected remote Crogenitor'
      : activeInterruptedMission.value
        ? `Continue ${activeInterruptedMission.value.label}`
        : 'Launch game (hold Shift to start another instance)')
const selectedRemoteProfile = computed(() => remoteProfiles.value.find(profile =>
  isSameRemoteServer(profile.serverAddress, remoteServerAddress.value) && profile.loginName === remoteIdentity.value))
const selectedRemoteServer = computed(() => remoteServers.value.find(server =>
  isSameRemoteServer(server.address, remoteServerAddress.value)) || remoteServers.value[0])
const selectedRemoteProfileLabel = computed(() => selectedRemoteProfile.value?.displayName || 'SELECT CROGENITOR')
const selectedRemoteProfileAvatar = computed(() => selectedRemoteProfile.value?.avatarUrl || '')
const selectedRemoteCheck = computed(() => remoteCheckFor(remoteServerAddress.value))
const classicServerState = computed(() => {
  if (launchPage.value !== 'remote') {
    if (status.value.isServerOnline) return 'Online'
    return status.value.serverError ? 'OFFLINE' : status.value.server || 'Starting'
  }
  if (isRemoteChecking.value) return 'Checking'
  if (!selectedRemoteCheck.value) return 'Not checked'
  if (!selectedRemoteCheck.value.isOnline) return 'OFFLINE'
  return selectedRemoteMaintenance.value ? 'Maintenance' : 'Online'
})
const selectedRemoteMaintenance = computed(() => {
  const panel = remotePanelMaintenance.value
  const panelDetails = panel && isSameRemoteServer(panel.address, remoteServerAddress.value) ? panel.details : null
  const connection = selectedRemoteCheck.value
  if (!connection?.isMaintenance) return panelDetails
  return {
    reason: connection.maintenanceReason || panelDetails?.reason,
    phase: connection.maintenancePhase || panelDetails?.phase,
    deadline: connection.maintenanceDeadline || panelDetails?.deadline,
  }
})
const isRemoteConnectionReady = computed(() => !isRemoteChecking.value &&
  selectedRemoteCheck.value?.isOnline && selectedRemoteCheck.value?.isVersionMatched &&
  !selectedRemoteMaintenance.value)
const remoteConnectionReason = computed(() => {
  const maintenance = selectedRemoteMaintenance.value
  if (maintenance) return maintenance.reason
    ? translate('Server maintenance: {0}', [maintenance.reason])
    : translate('The server is undergoing maintenance. Try again later.')
  if (isRemoteChecking.value) return 'Checking remote server availability and version…'
  const connection = selectedRemoteCheck.value
  if (!connection) return 'Check the remote server before launching.'
  if (!connection.isOnline) return connection.error || 'The remote server is offline or unreachable.'
  if (!connection.isVersionMatched) return connection.error || 'Server and launcher major/minor versions must match.'
  return ''
})
const selectedRemoteCampaignLevel = computed(() => Math.max(1, selectedRemoteProfile.value?.highestCampaignUnlocked || 1))
const selectedRemoteCampaignLabel = computed(() => campaignLabelFor(selectedRemoteCampaignLevel.value))
const selectedRemoteCampaignDetail = computed(() => campaignDetailFor(selectedRemoteCampaignLevel.value))
const isRemoteFormReady = computed(() => !!remoteServerAddress.value &&
  !remoteUsernameError(remoteIdentity.value) &&
  !remotePasswordError(remotePassword.value, !isRemoteRegistration.value && selectedRemoteProfile.value?.isPasswordRemembered))
const isServerPortValid = computed(() => isPortValid(configuredServerPort.value) && Number(configuredServerPort.value) <= 65534)
const launchProfiles = computed(() => [
  ...profiles.value.map(profile => ({ key:`play:${profile.loginName}`, kind:'play', profile })),
  ...modProfiles.value.map(profile => ({ key:`mod:${profile.loginName}`, kind:'mod', profile })),
  ...remoteProfiles.value.map(profile => ({ key:`remote:${profile.serverAddress}:${profile.loginName}`, kind:'remote', profile })),
].sort((first, second) => profileLastPlayedTime(second.profile) - profileLastPlayedTime(first.profile)))
const selectedLaunchKey = computed(() => {
  if (activePage.value === 'mod') return selectedModProfile.value ? `mod:${selectedModProfile.value}` : ''
  if (activePage.value === 'remote') return selectedRemoteProfile.value ? `remote:${selectedRemoteProfile.value.serverAddress}:${selectedRemoteProfile.value.loginName}` : ''
  return selectedProfileRecord.value ? `play:${selectedProfileRecord.value.loginName}` : ''
})
const isAutoLaunchReady = computed(() => {
  if (!isAutomationConfigurationLoaded.value || !isServiceSelectionReady.value || !selectedLaunchKey.value || luaConsole.value.isSelected) return false
  if (activePage.value === 'mod') return isModPlayReady.value
  if (activePage.value === 'remote') return !!selectedRemoteProfile.value && !isRemoteRegistration.value && isHeaderPlayEnabled.value
  return activePage.value === 'play' && isPlayEnabled.value && !isSelectedProfileRunning.value
})
watch(isAutoLaunchReady, isReady => {
  if (isReady) void maybeAutoLaunch()
  else cancelAutoLaunchCountdown()
})

watch(selectedLaunchKey, key => {
  if (key && ['play', 'remote', 'mod'].includes(activePage.value)) localStorage.setItem('darkspinner.launchProfile', key)
})
async function syncSelectedLocalServices() {
  if (!isServiceSelectionReady.value) return
  try { await SetLocalServicesRequired(launchPage.value !== 'remote') }
  catch (error) { recordError(error) }
}
watch([launchPage, isServiceSelectionReady], syncSelectedLocalServices)

function chooseLaunchProfile(key) {
  const entry = launchProfiles.value.find(candidate => candidate.key === key)
  if (!entry) return
  suppressAutoLaunch()
  if (entry.kind === 'remote') selectRemoteProfile(entry.profile)
  else if (entry.kind === 'mod') modPage.value?.selectProfile(entry.profile.loginName)
  else void chooseProfile(entry.profile.loginName)
  const isSameLaunchPage = entry.kind === launchPage.value
  showPage(entry.kind)
  if (isSameLaunchPage && entry.kind !== 'remote') void syncSelectedLocalServices()
}

async function createLaunchProfile(kind) {
  if (kind === 'mod') {
    modPage.value?.newProfile()
    showPage(kind)
    return
  }
  if (kind === 'remote') beginRemoteRegistration()
  showPage(kind)
  await nextTick()
  if (kind !== 'remote') await chooseProfile('__create__')
}

watch(identity, next => localStorage.setItem('darkspinner.identity', next))
watch(remoteServerAddress, next => localStorage.setItem('darkspinner.remoteServer', next))
watch(() => selectedRemoteProfile.value ? `${selectedRemoteProfile.value.serverAddress}:${selectedRemoteProfile.value.loginName}` : '', scheduleRemoteCheck)
watch(activePage, page => {
  if (remoteCheckTimer !== null) window.clearInterval(remoteCheckTimer)
  remoteCheckTimer = null
  if (page !== 'remote') return
  scheduleRemoteCheck()
  remoteCheckTimer = window.setInterval(refreshVisibleRemoteChecks, 30000)
}, { immediate:true })
watch(newProfileName, next => {
  const restricted = next.replace(/[^A-Za-z0-9]/g, '').slice(0, maximumProfileNameLength)
  if (restricted !== next) newProfileName.value = restricted
})
watch(selectedProfile, next => {
  if (next && next !== '__create__') localStorage.setItem('darkspinner.selectedProfile', next)
  cancelAutoLaunchCountdown()
  void refreshRunningProfiles()
})
watch(isAutoPatchEnabled, next => {
  if (next) void maybeAutoPatch()
})
watch(isAutoLaunchEnabled, next => {
  if (!next) {
    cancelAutoLaunchCountdown()
    return
  }
  hasAutoLaunchAttempted.value = false
  void maybeAutoLaunch()
})
watch(launcherFailure, () => { isLauncherFailureCopied.value = false })
watch(() => status.value.content, () => {
  contentPhaseStartedAt.value = Date.now()
  preparationProgressClock.value = contentPhaseStartedAt.value
})
const isProfileCreationReady = computed(() =>
  installation.value.isLocalReady && status.value.isAvatarReady &&
  isNewProfileNameValid.value && profileAvatars.value.length > 0 && status.value.isProfileStoreReady)
const readinessSummary = computed(() => {
  const failedSystem = statusRows.value.find(row => row.error)
  if (failedSystem) return { level:'error', label:`${failedSystem.label} failure`, message:failedSystem.error }
  const waitingSystem = statusRows.value.find(row => !row.ready)
  if (waitingSystem) return { level:'waiting', label:`${waitingSystem.label} pending`, message:waitingSystem.detail || status.value.message }
  if (!identity.value.trim()) return { level:'waiting', label:'Identity required', message:'Select a Crogenitor before launching.' }
  if (selectedProfileRecord.value?.isTutorialCompletionPending) return { level:'waiting', label:'Crogenitor update pending', message:'Tutorial completion is still being finalized.' }
  if (isSelectedProfileRunning.value) return { level:'ready', label:'Client active', message:'The selected Crogenitor already has a managed game client running.' }
  if (isBusy.value) return { level:'waiting', label:'Launch in progress', message:status.value.message || 'Waiting for the game client.' }
  if (!status.value.isPlayReady) return { level:'waiting', label:'Play unavailable', message:status.value.message || 'Launcher readiness has not completed.' }
  return { level:'ready', label:'Ready to launch', message:'Verification, authentication, and the local server are online.' }
})

function markProfilePlayed(loginName) {
  const connectionDT = new Date().toISOString()
  profiles.value = profiles.value.map(profile =>
    profile.loginName === loginName ? { ...profile, lastConnectionDt:connectionDT } : profile,
  )
}
watch(isPlayEnabled, next => {
  if (next && activePage.value === 'play') void refreshInterruptedMission()
})

watch(() => status.value.isServerOnline, isOnline => {
  serverConfigurationGeneration++
  isServerConfigurationLoaded.value = false
  isMatchmakingConfigurationLoaded.value = false
  serverConfigurationError.value = ''
  if (isOnline) void refreshServerConfiguration()
})

watch(() => status.value.isStartupBlocked, (isBlocked, wasBlocked) => {
  if (wasBlocked && !isBlocked) void initializeLauncherView()
})

onMounted(async () => {
  window.addEventListener('keydown', updateShiftKey)
  window.addEventListener('keyup', updateShiftKey)
  window.addEventListener('blur', clearShiftKey)
  EventsOn('darkspinner:status', next => {
    status.value = { ...status.value, ...next }
    showLauncherNotice(next.launcherNotice)
    if (next.isProfileStoreReady && !isProfileListLoaded.value) void refreshProfiles()
    if (next.isAvatarReady && profileAvatars.value.length === 0) void refreshAvatarAssets()
    if (next.isServerOnline && profiles.value.some(profile => profile.isTutorialCompletionPending)) void refreshProfiles()
    if (next.patch === 'Update available') void maybeAutoPatch()
  })
  await refreshLauncherLanguageConfiguration()
  status.value = { ...status.value, ...(await GetStatus()) }
  if (!status.value.isStartupBlocked) await initializeLauncherView()
})

async function initializeLauncherView() {
  if (isLauncherViewInitialized) return
  isLauncherViewInitialized = true
  luaConsole.value = await GetLuaConsole()
  if (luaConsole.value.isSelected) {
    activePage.value = 'lua'
    isInstallationLoaded.value = true
    return
  }
  showLauncherNotice(status.value.launcherNotice)
  installation.value = await GetInstallationStatus()
  integrationStatus.value = await GetLauncherIntegrationStatus()
  isInstallationLoaded.value = true
  if (isInstallationRequired.value) return
  await refreshRemoteProfiles()
  await refreshAutomationConfiguration()
  if (activePage.value === 'remote' && !selectedRemoteProfile.value) showPage('play')
  isServiceSelectionReady.value = true
  if (status.value.isAutoPlayRequested) isAutoLaunchEnabled.value = true
  if (status.value.identity) identity.value = status.value.identity
  await refreshProfiles()
  await refreshServerConfiguration()
  await refreshAvatarAssets()
  await refreshRunningProfiles()
  processStateTimer = window.setInterval(() => void refreshRunningProfiles(), 750)
  preparationProgressTimer = window.setInterval(() => { preparationProgressClock.value = Date.now() }, 100)
  await maybeAutoPatch()
  await maybeAutoLaunch()
}

onBeforeUnmount(() => {
  for (const url of textureURLs.values()) URL.revokeObjectURL(url)
  window.removeEventListener('keydown', updateShiftKey)
  window.removeEventListener('keyup', updateShiftKey)
  window.removeEventListener('blur', clearShiftKey)
  isRemoteViewDisposed = true
  if (remoteCheckTimer !== null) window.clearInterval(remoteCheckTimer)
  if (remoteCheckDelay !== null) window.clearTimeout(remoteCheckDelay)
  cancelAutoLaunchCountdown()
  if (processStateTimer !== null) window.clearInterval(processStateTimer)
  if (preparationProgressTimer !== null) window.clearInterval(preparationProgressTimer)
})

async function refreshRunningProfiles() {
  if (isProcessStateRefreshing) return
  isProcessStateRefreshing = true
  const selectedName = selectedProfile.value
  try {
    const [isRunning, isAdditionalDetected] = await Promise.all([
      selectedName && selectedName !== '__create__' ? IsProfileRunning(selectedName) : false,
      HasDetachedGameInstances(),
    ])
    isDetachedClientDetected.value = isAdditionalDetected
    if (selectedProfile.value !== selectedName) return
    const wasRunning = isSelectedProfileRunning.value
    isSelectedProfileRunning.value = isRunning
    if (wasRunning && !isRunning) await refreshInterruptedMission()
  } catch (error) { recordError(error) }
  finally { isProcessStateRefreshing = false }
}

async function refreshProfiles() {
  try {
    profiles.value = await GetProfiles() || []
    isProfileListLoaded.value = true
    if (!profiles.value.length) {
      selectedProfile.value = '__create__'
      await applyIdentity('')
      return
    }

    const retained = profiles.value.find(profile => profile.loginName === selectedProfile.value)
    const active = profiles.value.find(profile => profile.loginName === status.value.identity)
    const current = profiles.value.find(profile => profile.loginName === identity.value)
    const profile = retained || active || current || profiles.value[0]
    selectedProfile.value = profile.loginName
    await applyIdentity(profile.loginName)
  }
  catch (error) { recordError(error) }
}

async function refreshRemoteProfiles() {
  try {
    remoteProfiles.value = await GetRemoteProfiles() || []
    const selected = remoteProfiles.value.find(profile =>
      isSameRemoteServer(profile.serverAddress, remoteServerAddress.value) && profile.loginName === remoteIdentity.value) ||
      remoteProfiles.value.find(profile => isSameRemoteServer(profile.serverAddress, remoteServerAddress.value)) ||
      remoteProfiles.value[0]
    if (selected && !selectedRemoteProfile.value && !isRemoteRegistration.value) selectRemoteProfile(selected)
    scheduleRemoteCheck()
  }
  catch (error) { recordError(error) }
}

function remoteCheckFor(address) {
  return remoteChecks.value.find(connection => isSameRemoteServer(connection.address, address))
}

function remoteMaintenanceChanged(details, address) {
  const previous = remotePanelMaintenance.value
  remotePanelMaintenance.value = details?.is_admission_blocked ? { address, details } : null
  if (previous || remotePanelMaintenance.value) scheduleRemoteCheck()
}

function scheduleRemoteCheck() {
  if (remoteCheckDelay !== null) window.clearTimeout(remoteCheckDelay)
  if (isRemoteViewDisposed || activePage.value !== 'remote' || !selectedRemoteProfile.value) return
  remoteCheckDelay = window.setTimeout(refreshVisibleRemoteChecks, 300)
}

function refreshVisibleRemoteChecks() {
  if (activePage.value !== 'remote' || document.visibilityState === 'hidden' || !selectedRemoteProfile.value) return
  void refreshRemoteChecks()
}

async function refreshRemoteChecks() {
  if (isRemoteViewDisposed || (!selectedRemoteProfile.value && !isRemoteRegistration.value)) return
  const selectedAddress = remoteServerAddress.value
  if (!selectedAddress.trim()) return
  if (isRemoteChecking.value) {
    isRemoteCheckPending = true
    return
  }
  isRemoteCheckPending = false
  const addresses = [selectedAddress.trim()]
  const panelObservation = remotePanelMaintenance.value
  isRemoteChecking.value = true
  try {
    const connections = await CheckRemoteServers(addresses)
    if (!isRemoteViewDisposed) {
      remoteChecks.value = connections || []
      const connection = remoteCheckFor(selectedAddress)
      if (panelObservation && remotePanelMaintenance.value === panelObservation &&
          isSameRemoteServer(panelObservation.address, selectedAddress) &&
          connection?.isOnline && connection.isMaintenance === false) {
        remotePanelMaintenance.value = null
      }
    }
  } catch (error) {
    if (!isRemoteViewDisposed) remoteChecks.value = addresses.map(address => ({
      address, isOnline:false, isVersionMatched:false, error:visibleLauncherText(error),
    }))
  } finally {
    isRemoteChecking.value = false
    if (isRemoteCheckPending) void refreshRemoteChecks()
    else if (selectedAddress !== remoteServerAddress.value) scheduleRemoteCheck()
  }
}

async function scanRemoteServers() {
  if (isRemoteBusy.value) return
  isRemoteBusy.value = true
  remoteMessage.value = 'Looking for Darkspinner instances on private IPv4 networks...'
  try {
    remoteServers.value = await ScanRemoteServers(remoteServerAddress.value) || []
    if (remoteServers.value.length) {
      remoteServerAddress.value = remoteServers.value[0].address
      isRemoteServerMenuOpen.value = true
      remoteMessage.value = `${remoteServers.value.length} Darkspinner instance${remoteServers.value.length === 1 ? '' : 's'} detected.`
    } else {
      isRemoteServerMenuOpen.value = false
      remoteMessage.value = 'No Darkspinner instances responded. You can still enter an address manually.'
    }
  }
  catch (error) {
    isRemoteServerMenuOpen.value = false
    remoteMessage.value = visibleLauncherText(error)
  }
  finally { isRemoteBusy.value = false }
}

function selectRemoteServer(server) {
  remoteServerAddress.value = server.address
  isRemoteServerMenuOpen.value = false
}

function isSameRemoteServer(firstAddress, secondAddress) {
  const withDefaultPort = address => {
    const trimmedAddress = String(address || '').trim().toLowerCase()
    return trimmedAddress && !trimmedAddress.includes(':') ? `${trimmedAddress}:42127` : trimmedAddress
  }
  return withDefaultPort(firstAddress) === withDefaultPort(secondAddress)
}

function isPortValid(port) {
  return Number.isInteger(Number(port)) && Number(port) >= 1 && Number(port) <= 65535
}

async function refreshAutomationConfiguration() {
  serverConfigurationError.value = ''
  try {
    const configuration = await GetLauncherAutomationConfiguration()
    isAutoPatchEnabled.value = configuration.isAutoPatchEnabled ?? isAutoPatchEnabled.value
    isAutoLaunchEnabled.value = configuration.isAutoPlayEnabled ?? isAutoLaunchEnabled.value
    if (configuration.isAutoPatchEnabled === null) await SetAutoPatch(isAutoPatchEnabled.value)
    if (configuration.isAutoPlayEnabled === null) await SetAutoPlay(isAutoLaunchEnabled.value)
    localStorage.removeItem('darkspinner.autoPatch')
    localStorage.removeItem('darkspinner.autoLaunch')
    isAutomationConfigurationLoaded.value = true
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
}

async function refreshLauncherLanguageConfiguration() {
  try {
    launcherLanguageConfiguration.value = await GetLauncherLanguageConfiguration()
    configuredLauncherLocale.value = launcherLanguageConfiguration.value.locale
    setLauncherLocale(configuredLauncherLocale.value)
    isLauncherLanguageLoaded.value = true
    const skin = launcherLanguageConfiguration.value.skin
    if (!isSkinBusy.value && skin !== configuredSkin.value) {
      await applyLauncherSkin(skin, false)
    }
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
}

watch(suggestedSkin, () => {
  if (configuredSkin.value === 'suggested') void applyLauncherSkin('suggested', false)
})

const showcaseLogin = computed(() => {
  if (!['game', 'squad'].includes(appliedTheme.value) || !status.value.isContentReady || launchPage.value === 'remote') return ''
  return launchPage.value === 'mod' ? selectedModProfile.value : selectedProfileRecord.value?.loginName
})
watch([showcaseLogin, launchPage, () => status.value.state === 'running' || isSelectedProfileRunning.value],
  async ([login, page, isRunning], previous, onCleanup) => {
    if (login !== previous[0] || page !== previous[1]) squadPortraits.value = []
    if (!login || isRunning) return
    let isStale = false
    onCleanup(() => { isStale = true })
    try {
      const sources = await GetSquadPortraits(login, page === 'mod') || []
      if (isStale) return
      const portraits = (await Promise.all(sources.map(centerSquadPortrait))).filter(Boolean)
      if (isStale) return
      squadPortraits.value = portraits
      featuredMember.value = Math.floor(Math.random() * portraits.length)
    }
    catch (error) {
      if (!isStale) {
        squadPortraits.value = []
        console.warn('Squad Showcase', error)
      }
    }
  })

// Editor portraits can have uneven transparent margins around the creature.
async function centerSquadPortrait(source) {
  const image = new Image()
  image.src = source
  try { await image.decode() }
  catch { return '' }
  const width = image.naturalWidth
  const height = image.naturalHeight
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) return source
  context.drawImage(image, 0, 0)
  const pixels = context.getImageData(0, 0, width, height)
  let left = width, top = height, right = -1, bottom = -1
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (pixels.data[(y * width + x) * 4 + 3] < 12) continue
      left = Math.min(left, x)
      top = Math.min(top, y)
      right = Math.max(right, x)
      bottom = y
    }
  }
  if (right < left) return ''
  if (Math.abs(left + right + 1 - width) < 6 && Math.abs(top + bottom + 1 - height) < 6) return source
  canvas.width = right - left + 1
  canvas.height = bottom - top + 1
  context.putImageData(pixels, -left, -top)
  return canvas.toDataURL()
}

async function loadSkinTextures(theme) {
  const assets = await GetGameSkinAssets(theme)
  const pendingURLs = new Map()
  try {
    for (const [name, payload] of Object.entries(assets)) {
      if (textureURLs.has(name)) continue
      // Full HD data URLs exceed the browser's CSS custom property limit.
      const binary = atob(payload)
      const bytes = new Uint8Array(binary.length)
      for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
      pendingURLs.set(name, URL.createObjectURL(new Blob([bytes], { type:'image/png' })))
    }
    await Promise.all(Array.from(pendingURLs.values(), url => {
      const image = new Image()
      image.src = url
      return image.decode()
    }))
  }
  catch (error) {
    for (const url of pendingURLs.values()) URL.revokeObjectURL(url)
    throw error
  }
  for (const [name, url] of pendingURLs) {
    textureURLs.set(name, url)
    document.documentElement.style.setProperty('--skin-' + name, 'url("' + url + '")')
  }
  const count = Object.keys(assets).filter(name => name.startsWith(theme) && /\d$/.test(name)).length
  loadedSkins.set(theme, { count, random:1 + Math.floor(Math.random() * count) })
}

async function applyLauncherSkin(skin, isSaving = true) {
  if (isSkinBusy.value) return
  isSkinBusy.value = true
  skinError.value = ''
  const root = document.documentElement
  const suggestion = suggestedSkin.value
  const [theme, painting] = (skin === 'suggested' ? suggestion : skin).split('-')
  try {
    if (!loadedSkins.has(theme)) await loadSkinTextures(theme)
    if (isSaving) await SetLauncherSkin(skin)
    appliedTheme.value = theme
    root.classList.toggle('game-skin', theme === 'game' || theme === 'mission')
    root.classList.toggle('classic-skin', theme === 'classic' || theme === 'holiday')
    root.classList.toggle('holiday-skin', theme === 'holiday')
    root.classList.toggle('scene-skin', ['squad','planetary','holographic','armory','nemesis','invasion','nebula'].includes(theme))
    root.dataset.skin = theme
    const artwork = loadedSkins.get(theme)
    if (artwork.count) {
      root.dataset.artwork = painting || artwork.random
      root.style.setProperty('--skin-painting', 'var(--skin-' + theme + root.dataset.artwork + ')')
    } else {
      delete root.dataset.artwork
      root.style.removeProperty('--skin-painting')
    }
    configuredSkin.value = skin
  }
  catch (error) {
    console.error(error)
    if (!isSaving) configuredSkin.value = skin
    skinError.value = !loadedSkins.has(theme)
      ? 'Could not load the game skin. Check your game installation.'
      : 'Could not save the launcher skin.'
  }
  finally {
    isSkinBusy.value = false
    if (configuredSkin.value === 'suggested' && suggestion !== suggestedSkin.value) {
      void applyLauncherSkin('suggested', false)
    }
  }
}

async function saveLauncherLanguage() {
  if (isServerConfigurationBusy.value || !isLauncherLanguageLoaded.value) return
  isServerConfigurationBusy.value = true
  serverConfigurationError.value = ''
  try {
    await SetLauncherLocale(configuredLauncherLocale.value)
    launcherLanguageConfiguration.value.locale = configuredLauncherLocale.value
    setLauncherLocale(configuredLauncherLocale.value)
  }
  catch (error) {
    configuredLauncherLocale.value = launcherLanguageConfiguration.value.locale
    serverConfigurationError.value = visibleLauncherText(error)
  }
  finally { isServerConfigurationBusy.value = false }
}

async function setAutoPatch(isEnabled) {
  if (isAutomationConfigurationBusy.value) return
  isAutomationConfigurationBusy.value = true
  serverConfigurationError.value = ''
  try {
    await SetAutoPatch(isEnabled === true)
    isAutoPatchEnabled.value = isEnabled === true
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isAutomationConfigurationBusy.value = false }
}

async function setAutoPlay(isEnabled) {
  if (isAutomationConfigurationBusy.value) return
  isAutomationConfigurationBusy.value = true
  serverConfigurationError.value = ''
  try {
    await SetAutoPlay(isEnabled === true)
    isAutoLaunchEnabled.value = isEnabled === true
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isAutomationConfigurationBusy.value = false }
}

async function refreshServerConfiguration() {
  const generation = ++serverConfigurationGeneration
  isServerConfigurationLoaded.value = false
  serverConfigurationError.value = ''
  try {
    const configuration = await GetServerConfiguration()
    if (generation !== serverConfigurationGeneration) return
    serverConfiguration.value = configuration
    configuredServerPort.value = serverConfiguration.value.port
    configuredBindHost.value = serverConfiguration.value.bindHost
    configuredAdvertisedHost.value = serverConfiguration.value.advertisedHost
    configuredLocale.value = serverConfiguration.value.locale
    configuredSnapshotMode.value = serverConfiguration.value.snapshotMode
    isServerConfigurationLoaded.value = true
  }
  catch (error) {
    if (generation !== serverConfigurationGeneration) return
    serverConfigurationError.value = visibleLauncherText(error)
  }
  if (launchPage.value !== 'remote' && status.value.isServerOnline) await refreshMatchmakingConfiguration(generation)
  await refreshWineRunnerConfiguration()
}

function applyWineRunnerConfiguration(configuration) {
  wineRunnerConfiguration.value = configuration
  configuredWineRunner.value = configuration.selectedPath || systemWineRunner
}

async function refreshWineRunnerConfiguration() {
  try { applyWineRunnerConfiguration(await GetWineRunnerConfiguration()) }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
}

async function scanWineRunners() {
  if (isWineRunnerBusy.value) return
  isWineRunnerBusy.value = true
  serverConfigurationError.value = ''
  try { applyWineRunnerConfiguration(await ScanWineRunners()) }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isWineRunnerBusy.value = false }
}

function wineRunnerLabel(runner) {
  const version = runner.version && runner.version !== runner.label ? ` (${runner.version})` : ''
  const suffix = runner.isMissing ? ' — not installed' : ''
  return `${runner.kind} — ${runner.label}${version}${suffix}`
}

async function saveServerNetworkConfiguration() {
  if (!isServerPortValid.value || !isServerConfigurationReady.value) return
  if (Number(configuredServerPort.value) === Number(serverConfiguration.value.port)) return
  await applyServerConfiguration(false, true)
}

async function saveGeneralConfiguration() {
  if (isServerConfigurationBusy.value || !configuredLocale.value) return
  await applyServerConfiguration(true)
}

async function refreshMatchmakingConfiguration(generation = serverConfigurationGeneration) {
  isMatchmakingConfigurationLoaded.value = false
  if (!status.value.isServerOnline) return
  try {
    const configuration = await GetMatchmakingConfiguration()
    if (generation !== serverConfigurationGeneration || !status.value.isServerOnline) return
    configuredCampaignMatchmakingBotSize.value = String(configuration.campaignMatchmakingBotSize)
    isConfiguredCampaignBotSquadMirroringEnabled.value = configuration.isCampaignBotSquadMirroringEnabled
    isMatchmakingConfigurationLoaded.value = true
  }
  catch (error) {
    if (generation === serverConfigurationGeneration && status.value.isServerOnline) serverConfigurationError.value = visibleLauncherText(error)
  }
}

async function saveMatchmakingConfiguration() {
  if (launchPage.value === 'remote' || !isServerConfigurationReady.value || !isMatchmakingConfigurationLoaded.value) return
  isServerConfigurationBusy.value = true
  serverConfigurationError.value = ''
  try {
    const configuration = await SetMatchmakingConfiguration({
      campaignMatchmakingBotSize:Number(configuredCampaignMatchmakingBotSize.value),
      isCampaignBotSquadMirroringEnabled:isConfiguredCampaignBotSquadMirroringEnabled.value,
    })
    configuredCampaignMatchmakingBotSize.value = String(configuration.campaignMatchmakingBotSize)
    isConfiguredCampaignBotSquadMirroringEnabled.value = configuration.isCampaignBotSquadMirroringEnabled
  }
  catch (error) {
    await refreshMatchmakingConfiguration()
    serverConfigurationError.value = visibleLauncherText(error)
  }
  finally { isServerConfigurationBusy.value = false }
}

async function saveSnapshotConfiguration() {
  if (isServerConfigurationBusy.value || configuredSnapshotMode.value === serverConfiguration.value.snapshotMode) return
  isServerConfigurationBusy.value = true
  serverConfigurationError.value = ''
  const configuration = serverConfiguration.value
  try {
    serverConfiguration.value = await SetServerConfiguration({
      port:configuration.port,
      locale:configuration.locale, snapshotMode:configuredSnapshotMode.value,
      bindHost:configuration.bindHost, advertisedHost:configuration.advertisedHost,
    })
    configuredSnapshotMode.value = serverConfiguration.value.snapshotMode
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isServerConfigurationBusy.value = false }
}

async function setSkipCinematic(isSkipped) {
  serverConfigurationError.value = ''
  try {
    const isEnabled = isSkipped === true
    await SetSkipCinematic(isEnabled)
    status.value.isCinematicSkipped = isEnabled
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
}

async function setSkipIntro(isSkipped) {
  if (isServerConfigurationBusy.value) return
  isServerConfigurationBusy.value = true
  serverConfigurationError.value = ''
  try {
    const isEnabled = isSkipped === true
    await SetSkipIntro(isEnabled)
    status.value.isIntroSkipped = isEnabled
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isServerConfigurationBusy.value = false }
}

async function applyServerConfiguration(isGeneralOnly = false, isNetworkOnly = false) {
  isServerConfigurationBusy.value = true
  serverConfigurationError.value = ''
  const req = {
    port:isGeneralOnly ? serverConfiguration.value.port : Number(configuredServerPort.value),
    locale:isNetworkOnly ? serverConfiguration.value.locale : configuredLocale.value,
    snapshotMode:isGeneralOnly || isNetworkOnly ? serverConfiguration.value.snapshotMode : configuredSnapshotMode.value,
    bindHost:isGeneralOnly ? serverConfiguration.value.bindHost : configuredBindHost.value,
    advertisedHost:isGeneralOnly ? serverConfiguration.value.advertisedHost : configuredAdvertisedHost.value,
  }
  const selectedWineRunnerPath = configuredWineRunner.value === systemWineRunner ? '' : configuredWineRunner.value
  if (!isNetworkOnly && wineRunnerConfiguration.value.isSupported && selectedWineRunnerPath !== wineRunnerConfiguration.value.selectedPath) {
    try { applyWineRunnerConfiguration(await SetWineRunner(selectedWineRunnerPath)) }
    catch (error) {
      serverConfigurationError.value = visibleLauncherText(error)
      isServerConfigurationBusy.value = false
      return
    }
  }
  try {
    serverConfiguration.value = await SetServerConfiguration(req)
    if (!isGeneralOnly) {
      configuredServerPort.value = serverConfiguration.value.port
      configuredBindHost.value = serverConfiguration.value.bindHost
      configuredAdvertisedHost.value = serverConfiguration.value.advertisedHost
      if (!isNetworkOnly) configuredSnapshotMode.value = serverConfiguration.value.snapshotMode
    }
    configuredLocale.value = serverConfiguration.value.locale
  }
  catch (error) { serverConfigurationError.value = visibleLauncherText(error) }
  finally { isServerConfigurationBusy.value = false }
}

function chooseRemoteServerAddress(address) {
  const server = remoteServers.value.find(candidate => candidate.address === address)
  if (server) selectRemoteServer(server)
}

function selectRemoteProfile(profile) {
  isRemoteUsernameTouched.value = false
  isRemotePasswordTouched.value = false
  remoteServerAddress.value = profile.serverAddress
  remoteIdentity.value = profile.loginName
  remotePassword.value = ''
  isRemotePasswordRemembered.value = profile.isPasswordRemembered
  isRemoteRegistration.value = false
  remoteMessage.value = profile.isPasswordRemembered ? 'Saved password ready.' : 'Enter the password for this Crogenitor.'
}

function beginRemoteRegistration() {
  isRemoteUsernameTouched.value = false
  isRemotePasswordTouched.value = false
  isRemoteServerMenuOpen.value = false
  isRemoteRegistration.value = true
  remoteIdentity.value = ''
  remotePassword.value = ''
  isRemotePasswordRemembered.value = true
  isTutorialSkipped.value = true
  remoteMessage.value = 'Choose a Crogenitor photo, name, and password for this server.'
}

function cancelRemoteRegistration() {
  isRemoteRegistration.value = false
  isRemoteServerMenuOpen.value = false
  remotePassword.value = ''
  isTutorialSkipped.value = true
  const profile = remoteProfiles.value.find(candidate =>
    isSameRemoteServer(candidate.serverAddress, remoteServerAddress.value)) || remoteProfiles.value[0]
  if (profile) selectRemoteProfile(profile)
}

async function submitRemoteAccount() {
  isRemoteUsernameTouched.value = true
  isRemotePasswordTouched.value = true
  if (!isRemoteFormReady.value || !isRemoteConnectionReady.value || isRemoteBusy.value) return
  isRemoteBusy.value = true
  try {
    if (isRemoteRegistration.value) {
      await RegisterRemoteProfile(remoteServerAddress.value, remoteIdentity.value.trim(), remotePassword.value, selectedAvatarId.value, isRemotePasswordRemembered.value, isTutorialSkipped.value)
      remoteMessage.value = 'Remote Crogenitor registered or signed in and saved.'
      isRemoteRegistration.value = false
      isTutorialSkipped.value = true
    } else {
      await LoginRemoteProfile(remoteServerAddress.value, remoteIdentity.value.trim(), remotePassword.value, isRemotePasswordRemembered.value)
      remoteMessage.value = 'Remote credentials verified.'
    }
    await refreshRemoteProfiles()
    if (isRemotePasswordRemembered.value) remotePassword.value = ''
  }
  catch (error) { remoteMessage.value = remoteErrorText(error) }
  finally { isRemoteBusy.value = false }
}

async function launchRemote() {
  isRemoteUsernameTouched.value = true
  isRemotePasswordTouched.value = true
  if (!isRemoteFormReady.value || isRemoteBusy.value || isBusy.value) return
  if (!isRemoteConnectionReady.value) {
    remoteMessage.value = remoteConnectionReason.value
    remoteLoginFailure.value = remoteMessage.value
    return
  }
  isRemoteBusy.value = true
  try {
    await refreshRemoteChecks()
    if (!isRemoteConnectionReady.value) {
      remoteMessage.value = remoteConnectionReason.value
      remoteLoginFailure.value = remoteMessage.value
      return
    }
    await LaunchRemoteProfile(remoteServerAddress.value, remoteIdentity.value.trim(), remotePassword.value, isRemotePasswordRemembered.value)
    activeClientRoute.value = 'remote'
    status.value = { ...status.value, ...(await GetStatus()) }
    remoteMessage.value = 'Remote game launch requested.'
    await refreshRemoteProfiles()
    if (isRemotePasswordRemembered.value) remotePassword.value = ''
  }
  catch (error) {
    remoteMessage.value = remoteErrorText(error)
    remoteLoginFailure.value = remoteMessage.value
  }
  finally { isRemoteBusy.value = false }
}

async function refreshAvatarAssets() {
  try {
    profileAvatars.value = await GetProfileAvatars() || []
    if (!profileAvatars.value.some(avatar => avatar.id === selectedAvatarId.value) && profileAvatars.value.length) {
      selectedAvatarId.value = profileAvatars.value[0].id
    }
    if (profileAvatars.value.length) await refreshProfilePortraits()
  }
  catch (error) { recordError(error) }
}

async function refreshProfilePortraits() {
  if (!isProfileListLoaded.value) return
  try { profiles.value = await GetProfiles() || [] }
  catch (error) { recordError(error) }
}

async function createProfile() {
  const name = newProfileName.value.trim()
  if (!/^[A-Za-z0-9]{1,20}$/.test(name)) {
    recordError('Crogenitor name must be 1–20 letters or numbers')
    return
  }
  isProfileCreationBusy.value = true
  try {
    await CreateProfile(name, selectedAvatarId.value, isTutorialSkipped.value)
    selectedProfile.value = name
    await refreshProfiles()
    newProfileName.value = ''
    isTutorialSkipped.value = true
  }
  catch (error) { recordError(error) }
  finally { isProfileCreationBusy.value = false }
}

async function selectProfile() {
  if (selectedProfile.value === '__create__') return
  await applyIdentity(selectedProfile.value)
}

async function applyIdentity(profileName) {
  identity.value = profileName
  status.value = { ...status.value, ...(await SetIdentity(profileName)) }
  await refreshInterruptedMission()
}

async function refreshInterruptedMission() {
  const profileName = selectedProfile.value
  interruptedMission.value = null
  if (!profileName || profileName === '__create__' || !status.value.isServerOnline) return
  try {
    const mission = await GetInterruptedMission(profileName)
    if (selectedProfile.value === profileName && mission?.isAvailable) {
      interruptedMission.value = mission
    }
  }
  catch (error) { recordError(error) }
}


async function chooseProfile(profileName) {
  selectedProfile.value = profileName
  if (profileName !== '__create__') await selectProfile()
}





async function play() {
  try {
    const profileName = selectedProfile.value
    if (!profileName || profileName === '__create__') return
    if (await IsProfileRunning(profileName)) {
      isRunningGameConfirmOpen.value = true
      return
    }
    await launchStandardGame()
  } catch (error) { recordError(error) }
}

async function launchStandardGame() {
    const profileName = selectedProfile.value
    if (!profileName || profileName === '__create__') return
    const offeredGameID = interruptedMission.value?.gameId
    await applyIdentity(profileName)
    const mission = await GetInterruptedMission(profileName)
    if (selectedProfile.value !== profileName) return
    interruptedMission.value = mission?.isAvailable ? mission : null
    // A newly discovered resume must expose Continue / Start Fresh first.
    if (mission?.isAvailable && offeredGameID !== mission.gameId) return
    await launchSelectedProfile()
}

async function replaceRunningGame() {
  if (isRunningGameConfirmBusy.value) return
  isRunningGameConfirmBusy.value = true
  try {
    await CloseRunningProfile(selectedProfile.value)
    isRunningGameConfirmOpen.value = false
    await launchStandardGame()
  }
  catch (error) { recordError(error) }
  finally { isRunningGameConfirmBusy.value = false }
}

async function launchSelectedProfile() {
  const profileName = selectedProfile.value
  await Play()
  markProfilePlayed(profileName)
  activeClientRoute.value = 'play'
  isGameLaunchedThisSession.value = true
}

async function startFresh() {
  if (isMissionChoiceBusy.value) return
  const profileName = selectedProfile.value
  if (!profileName || profileName === '__create__') return
  isMissionChoiceBusy.value = true
  try {
    await DiscardInterruptedMission(profileName)
    interruptedMission.value = null
    await applyIdentity(profileName)
    await launchSelectedProfile()
  }
  catch (error) { recordError(error) }
  finally { isMissionChoiceBusy.value = false }
}

async function deleteProfile() {
  const profile = profilePendingDelete.value
  if (!profile || isBusy.value) return
  isProfileDeletionBusy.value = true
  try {
    if (profile.isModded) {
      await DeleteModProfile(profile.loginName)
      profilePendingDelete.value = null
      await modPage.value?.refresh()
      return
    }
    await DeleteProfile(profile.loginName)
    if (identity.value === profile.loginName) {
      localStorage.removeItem('darkspinner.identity')
      identity.value = ''
    }
    if (selectedProfile.value === profile.loginName) {
      localStorage.removeItem('darkspinner.selectedProfile')
      selectedProfile.value = ''
    }
    profilePendingDelete.value = null
    await refreshProfiles()
  }
  catch (error) { recordError(error) }
  finally { isProfileDeletionBusy.value = false }
}

function requestDeleteProfile() {
  if (isProfileActionDisabled.value) return
  const isModded = activePage.value === 'mod'
  const profile = isModded
    ? modProfiles.value.find(candidate => candidate.loginName === selectedModProfile.value)
    : selectedProfileRecord.value
  if (!profile) return
  profilePendingDelete.value = { ...profile, isModded }
}


function requestResetProfileDisplay(profile) {
  const isModded = activePage.value === 'mod'
  if (isModded) profile = modProfiles.value.find(candidate => candidate.loginName === selectedModProfile.value)
  if (!profile || isProfileActionDisabled.value) return
  profilePendingDisplayReset.value = { ...profile, isModded }
}

async function resetProfileDisplay() {
  const profile = profilePendingDisplayReset.value
  if (!profile || isProfileActionDisabled.value) return
  isProfileDisplayResetBusy.value = true
  try {
    if (profile.isModded) await ResetModProfileDisplay(profile.loginName)
    else await ResetProfileDisplay(profile.loginName, profile.serverAddress || '')
    profilePendingDisplayReset.value = null
  }
  catch (error) { recordError(error) }
  finally { isProfileDisplayResetBusy.value = false }
}

async function remotePasswordChanged(result) {
  remotePassword.value = ''
  isRemotePasswordRemembered.value = !!result.is_cache_updated && !!result.isPasswordRemembered
  await refreshRemoteProfiles()
}

function requestRemoteProfileDelete(isLocalOnly = false) {
  if (!selectedRemoteProfile.value || isRemoteBusy.value) return
  remoteProfilePendingDelete.value = { ...selectedRemoteProfile.value, isLocalOnly }
  remoteDeletionError.value = ''
  remoteDeletionPassword.value = ''
}

function cancelRemoteProfileDelete() {
  if (isRemoteDeletionBusy.value) return
  remoteProfilePendingDelete.value = null
  remoteDeletionError.value = ''
  remoteDeletionPassword.value = ''
}

async function deleteRemoteProfile() {
  const profile = remoteProfilePendingDelete.value
  if (!profile || isRemoteDeletionBusy.value) return
  const passwordError = profile.isLocalOnly ? '' : remotePasswordError(remoteDeletionPassword.value, profile.isPasswordRemembered)
  if (passwordError) {
    remoteDeletionError.value = passwordError
    return
  }
  isRemoteDeletionBusy.value = true
  remoteDeletionError.value = ''
  try {
    if (profile.isLocalOnly) await DeleteRemoteConnection(profile.serverAddress, profile.loginName)
    else await DeleteRemoteProfile(profile.serverAddress, profile.loginName, remoteDeletionPassword.value)
    remoteProfilePendingDelete.value = null
    remoteDeletionPassword.value = ''
    await refreshRemoteProfiles()
    if (!remoteProfiles.value.length) {
      remoteIdentity.value = ''
    }
    remoteMessage.value = profile.isLocalOnly ? 'Saved connection deleted.' : `Remote Crogenitor deleted from ${profile.serverAddress}.`
  }
  catch (error) {
    const failure = remoteErrorText(error)
    remoteDeletionError.value = failure === 'Username or password is incorrect.'
      ? "The server rejected this Crogenitor's credentials. Enter the correct password and try again."
      : failure
  }
  finally { isRemoteDeletionBusy.value = false }
}

async function refreshInstallation() {
  isInstallationBusy.value = true
  try {
    installation.value = await RefreshInstallationStatus()
    if (installation.value.isLocalReady) await RestartLauncher()
  }
  catch (error) { recordError(error) }
  finally { isInstallationBusy.value = false }
}

async function openSteamInstall() {
  isInstallationBusy.value = true
  try { await OpenSteamDemoInstall() }
  catch (error) { recordError(error) }
  finally { isInstallationBusy.value = false }
}

function openReportComposer() {
  reportResult.value = null
  reportShareMessage.value = ''
  isReportComposerOpen.value = true
}

function closeReportActionsMenu() {
  if (reportActionsMenu.value) reportActionsMenu.value.open = false
}

async function openSquadComposer() {
  closeReportActionsMenu()
  isReportComposerOpen.value = false
  await nextTick()
  squadSnapshot.value = null
  squadSnapshotMessage.value = ''
  const selectedProfileRecord = profiles.value.find(profile => profile.loginName === selectedProfile.value)
  selectedSquadProfiles.value = selectedProfileRecord ? [selectedProfileRecord.loginName] : []
  isSquadComposerOpen.value = true
  if (selectedSquadProfiles.value.length) void prepareSquadSnapshot(selectedSquadProfiles.value)
}

function changeSquadProfile(profileName, event) {
  const selectedProfileNames = new Set(selectedSquadProfiles.value)
  if (event.target.checked) selectedProfileNames.add(profileName)
  else selectedProfileNames.delete(profileName)
  selectedSquadProfiles.value = [...selectedProfileNames]
  squadSnapshot.value = null
  squadSnapshotMessage.value = ''
  if (selectedSquadProfiles.value.length === 0) {
    squadSnapshotRequestGeneration.value++
    isSquadSnapshotBusy.value = false
    return
  }
  void prepareSquadSnapshot(selectedSquadProfiles.value)
}

async function prepareSquadSnapshot(profileNames) {
  const requestGeneration = ++squadSnapshotRequestGeneration.value
  isSquadSnapshotBusy.value = true
  squadSnapshot.value = null
  squadSnapshotMessage.value = ''
  try {
    const snapshot = await GetSquadSnapshot([...profileNames])
    if (requestGeneration !== squadSnapshotRequestGeneration.value) return
    squadSnapshot.value = snapshot
    squadSnapshotMessage.value = 'Snapshot ready. Nothing has been uploaded.'
  }
  catch (error) {
    if (requestGeneration === squadSnapshotRequestGeneration.value) {
      squadSnapshotMessage.value = visibleLauncherText(error)
    }
  }
  finally {
    if (requestGeneration === squadSnapshotRequestGeneration.value) isSquadSnapshotBusy.value = false
  }
}

async function copySquadSnapshot() {
  if (!isSquadSnapshotReady.value) return
  try {
    await ClipboardSetText(squadSnapshotJSON.value)
    squadSnapshotMessage.value = 'JSON copied to the clipboard. Review it before sharing.'
  }
  catch (error) { squadSnapshotMessage.value = visibleLauncherText(error) }
}

function downloadSquadSnapshot() {
  if (!isSquadSnapshotReady.value) return
  const blob = new Blob([squadSnapshotJSON.value], { type:'application/json' })
  const downloadURL = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = downloadURL
  link.download = 'darkspinner-crogenitor-squads.json'
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(downloadURL), 0)
  squadSnapshotMessage.value = 'JSON downloaded. Attach it if the GitHub issue text box cannot fit the snapshot.'
}

async function createSquadIssue() {
  if (!isSquadSnapshotReady.value) return
  const title = `Here is a snapshot of my Crogenitor ${squadCount.value} squads`
  const issueURL = new URL('https://github.com/darkspinnet/darkspin/issues/new')
  issueURL.searchParams.set('title', title)
  issueURL.searchParams.set('body', isSquadSnapshotLarge.value
    ? 'Paste the copied JSON squad snapshot below. If GitHub reports that it is too large, attach the downloaded JSON file instead.'
    : 'Paste the JSON squad snapshot copied by Darkspinner below.')
  try {
    await ClipboardSetText(squadSnapshotJSON.value)
    squadSnapshotMessage.value = 'JSON copied. Paste it into the new GitHub issue, then review and submit.'
    BrowserOpenURL(issueURL.href)
  }
  catch (error) { squadSnapshotMessage.value = visibleLauncherText(error) }
}

function closeReportComposer() {
  if (isReportBusy.value) return
  isReportComposerOpen.value = false
}

async function sendReport() {
  const title = reportTitle.value.trim()
  if (!title || isReportBusy.value) return
  isReportBusy.value = true
  try {
    const report = await SendReport(title)
    reportResult.value = { ...report, title, version:status.value.version }
    reportShareMessage.value = ''
    isReportComposerOpen.value = false
    reportTitle.value = ''
  }
  catch (error) { recordError(error) }
  finally { isReportBusy.value = false }
}

async function openReportFolder() {
  try { await OpenReportFolder() }
  catch (error) { recordError(error) }
}

async function compactSnapshots() {
  if (isSnapshotCompactBusy.value) return
  isSnapshotCompactBusy.value = true
  isSnapshotCompactComplete.value = false
  try {
    const result = await CompactSnapshots()
    isSnapshotCompactComplete.value = !result.warning
    if (result.warning) console.warn('Snapshot compaction warning', result.warning)
  }
  catch (error) { console.warn('Snapshot compaction failed', error) }
  finally { isSnapshotCompactBusy.value = false }
}

function openMyReports() {
  BrowserOpenURL(myReportsURL)
}

async function openReportIssue() {
  if (!reportResult.value) return
  reportShareMessage.value = ''
  try {
    if (reportIssueDraft.value.isLong) {
      const isCopied = await ClipboardSetText(reportIssueBody.value)
      if (!isCopied) throw new Error('Could not copy the GitHub issue template.')
      reportShareMessage.value = 'Issue template copied. Paste it into GitHub, add the bug details, then attach every report ZIP.'
    } else {
      reportShareMessage.value = 'GitHub opened with your report details. Open the bug folder and drag the ZIP into the issue before submitting.'
    }
    BrowserOpenURL(reportIssueDraft.value.url)
  }
  catch (error) { reportShareMessage.value = visibleLauncherText(error) }
}

async function openChangelog() {
  isChangelogOpen.value = true
  if (changelogText.value || isChangelogLoading.value) return
  isChangelogLoading.value = true
  changelogError.value = ''
  try {
    const response = await fetch('./changelog.md', { cache:'no-store' })
    if (!response.ok) throw new Error(`Changelog unavailable (${response.status})`)
    changelogText.value = await response.text()
  }
  catch (error) { changelogError.value = visibleLauncherText(error) }
  finally { isChangelogLoading.value = false }
}

async function relocateLauncher() {
  isInstallationBusy.value = true
  try {
    await RelocateToGameRoot({
      isStartMenuShortcut: isStartMenuShortcut.value,
      isDesktopShortcut: isDesktopShortcut.value,
      isSteamLaunch: isSteamLaunch.value,
    })
  }
  catch (error) {
    recordError(error)
    isInstallationBusy.value = false
  }
}

function cancelProfileCreation() {
  if (isFirstRunOnboarding.value) return
  selectedProfile.value = identity.value || profiles.value[0]?.loginName || ''
  newProfileName.value = ''
  isTutorialSkipped.value = true
}

async function maybeAutoLaunch() {
  if (!isAutoLaunchReady.value || !isAutoLaunchEnabled.value || hasAutoLaunchAttempted.value || isAutoLaunchCounting.value) return
  if (statusRows.value.some(row => row.error)) return
  const key = selectedLaunchKey.value
  if (retainedLaunchKey && key !== retainedLaunchKey) return
  if (activePage.value === 'play') {
    await refreshInterruptedMission()
  }
  if (selectedLaunchKey.value !== key || !isAutoLaunchReady.value || !isAutoLaunchEnabled.value || hasAutoLaunchAttempted.value) return
  hasAutoLaunchAttempted.value = true
  autoLaunchKey = key
  autoLaunchCountdown.value = 3
  autoLaunchTimer = window.setInterval(advanceAutoLaunch, 1000)
}

async function advanceAutoLaunch() {
  if (!isAutoLaunchReady.value || !isAutoLaunchEnabled.value || selectedLaunchKey.value !== autoLaunchKey) {
    cancelAutoLaunchCountdown()
    return
  }
  autoLaunchCountdown.value -= 1
  if (autoLaunchCountdown.value > 0) return
  cancelAutoLaunchCountdown()
  await requestLaunch()
}

async function requestPatch() {
  if (status.value.isPatchActive || isPreparationActive.value) {
    if (isPatchCancelRequested.value) return
    isPatchCancelRequested.value = true
    try { await CancelPatch() }
    catch (error) { recordError(error) }
    finally { isPatchCancelRequested.value = false }
    return
  }
  if (status.value.state === 'cancelled') {
    isPatchRequestBusy.value = true
    try { await RestartLauncher() }
    catch (error) { recordError(error) }
    finally { isPatchRequestBusy.value = false }
    return
  }
  if (isPatchRequestBusy.value || !status.value.isGameReady || status.value.isStartupBlocked) return
  isPatchRequestBusy.value = true
  try { await Patch() }
  catch (error) { recordError(error) }
  finally { isPatchRequestBusy.value = false }
}

async function maybeAutoPatch() {
  if (!isAutomationConfigurationLoaded.value || !isAutoPatchEnabled.value || status.value.state !== 'ready' ||
    status.value.patch !== 'Update available' || isPatchBusy.value) return
  await requestPatch()
}

function cancelAutoLaunchCountdown() {
  if (autoLaunchTimer !== null) window.clearInterval(autoLaunchTimer)
  autoLaunchTimer = null
  autoLaunchCountdown.value = 0
  autoLaunchKey = ''
}

function suppressAutoLaunch() {
  hasAutoLaunchAttempted.value = true
  cancelAutoLaunchCountdown()
}

function handleLauncherInteraction(event) {
  if (!isAutoLaunchEnabled.value) return
  const target = event.target instanceof Element ? event.target : null
  if (target?.closest('.play-action')) return
  suppressAutoLaunch()
}

function handlePlayButton(event) {
  if (isAutoLaunchCounting.value) {
    suppressAutoLaunch()
    return
  }
  if (activePage.value === 'remote' && isRemoteRegistration.value) {
    void submitRemoteAccount()
    return
  }
  void requestLaunch(activePage.value === 'play' && event?.shiftKey ? 'additional' : 'play')
}

const acceptedPathKey = 'darkspinner.acceptedLongGamePath'

async function requestLaunch(action = 'play') {
  if (isPathCheckBusy.value || longPathWarning.value) return
  suppressAutoLaunch()
  const page = activePage.value
  const key = selectedLaunchKey.value
  const name = page === 'mod' ? selectedModProfile.value : page === 'remote' ? remoteIdentity.value.trim() : selectedProfile.value
  const address = page === 'remote' ? remoteServerAddress.value : ''
  isPathCheckBusy.value = true
  try {
    const path = await GetLongGamePath(name, address, page === 'mod')
    if (page !== activePage.value || key !== selectedLaunchKey.value) return
    if (path && localStorage.getItem(acceptedPathKey) !== path) {
      isPathAcceptedAlways.value = false
      longPathWarning.value = { path, page, key, action }
      return
    }
    await launchAfterPathCheck(action)
  } catch (error) { recordError(error) }
  finally { isPathCheckBusy.value = false }
}

function acceptLongPath() {
  const pending = longPathWarning.value
  longPathWarning.value = null
  if (!pending || pending.page !== activePage.value || pending.key !== selectedLaunchKey.value) return
  if (isPathAcceptedAlways.value) localStorage.setItem(acceptedPathKey, pending.path)
  void launchAfterPathCheck(pending.action)
}

async function launchAfterPathCheck(action) {
  if (action === 'fresh') return startFresh()
  if (action === 'additional') return startAdditionalLocalGame()
  if (activePage.value === 'mod') return modPage.value?.launch()
  if (activePage.value === 'remote') return launchRemote()
  return play()
}

async function stopActiveClient() {
  if (isClientStopBusy.value || !isAttachedKillVisible.value) return
  isClientStopBusy.value = true
  cancelAutoLaunchCountdown()
  try {
    await CloseRunningGame()
    activeClientRoute.value = ''
    await refreshRunningProfiles()
  }
  catch (error) { recordError(error) }
  finally { isClientStopBusy.value = false }
}

function showPage(page) {
  if (page === activePage.value) return
  suppressAutoLaunch()
  if (page === 'remote') {
    void refreshRemoteProfiles()
  }
  if (page === 'config') {
    void refreshLauncherLanguageConfiguration()
    void refreshServerConfiguration()
    void refreshIntegrations()
  }
  if (['play', 'remote', 'mod'].includes(page)) launchPage.value = page
  activePage.value = page
}

async function refreshIntegrations() {
  integrationStatus.value.error = ''
  try { integrationStatus.value = await GetLauncherIntegrationStatus() }
  catch (error) { integrationStatus.value.error = visibleLauncherText(error) }
}

async function repairIntegration(kind) {
  if (isManagementBusy.value) return
  isManagementBusy.value = true
  integrationStatus.value.error = ''
  try { integrationStatus.value = await RepairLauncherIntegration(kind) }
  catch (error) { integrationStatus.value.error = visibleLauncherText(error) }
  finally { isManagementBusy.value = false }
}

async function removeIntegration(kind) {
  if (isManagementBusy.value) return
  isManagementBusy.value = true
  integrationStatus.value.error = ''
  try { integrationStatus.value = await RemoveLauncherIntegration(kind) }
  catch (error) { integrationStatus.value.error = visibleLauncherText(error) }
  finally { isManagementBusy.value = false }
}


function updateShiftKey(event) {
  isShiftHeld.value = event.shiftKey
}

function clearShiftKey() {
  isShiftHeld.value = false
}

async function startAdditionalLocalGame() {
  if (!isAdditionalLaunchReady.value) return
  const profileName = selectedProfile.value
  isAdditionalLaunchBusy.value = true
  try {
    await StartDetachedGameInstance(profileName)
    markProfilePlayed(profileName)
    isGameLaunchedThisSession.value = true
    await refreshRunningProfiles()
  }
  catch (error) { recordError(error) }
  finally { isAdditionalLaunchBusy.value = false }
}

async function uninstallDarkspinner() {
  if (isManagementBusy.value) return
  isManagementBusy.value = true
  try { await UninstallDarkspinner() }
  catch (error) {
    recordError(error)
    isManagementBusy.value = false
    isUninstallConfirmOpen.value = false
  }
}

function visibleLauncherText(message) {
  if (String(message ?? '').includes('shortcut_not_owned')) return 'This shortcut points to another application or Darkspinner installation and cannot be deleted here.'
  return String(message ?? '')
    .replace(/\bprofiles\b/giu, 'Crogenitors')
    .replace(/\bprofile\b/giu, 'Crogenitor')
}
function showLauncherNotice(message) {
  const notice = visibleLauncherText(message)
  if (notice && notice !== dismissedLauncherNotice) launcherNotice.value = notice
}
function dismissLauncherNotice() {
  dismissedLauncherNotice = launcherNotice.value
  launcherNotice.value = ''
}
async function saveElevationPreference(isAllowed) {
  if (isElevationPreferenceBusy.value) return
  isElevationPreferenceBusy.value = true
  elevationPreferenceError.value = ''
  try {
    await SetElevatedLaunchAllowed(isAllowed)
    status.value = { ...status.value, isElevatedLaunchAllowed:isAllowed }
  } catch {
    elevationPreferenceError.value = 'Could not save the administrator launch preference.'
  } finally {
    isElevationPreferenceBusy.value = false
  }
}
function recordError(error) {
  status.value = { ...status.value, lastRun:visibleLauncherText(error), isLastRunFailure:true, launchHelpUrl:'', isLaunchHelpRequested:false }
}
async function copyLauncherFailure() {
  if (!launcherFailure.value) return
  const errorReport = `Darkspinner ${status.value.version || 'unknown version'}\n${launcherFailure.value}`
  isLauncherFailureCopied.value = await ClipboardSetText(errorReport)
}
</script>

<template>
  <main class="spinner-shell" :class="{ onboarding:isInstallationRequired, management:['remote', 'config', 'mod'].includes(activePage), 'remote-accent':activePage === 'remote', 'mod-accent':activePage === 'mod' }" @pointerdown.capture="handleLauncherInteraction" @keydown.capture="handleLauncherInteraction">
    <Tabs v-if="!status.isStartupBlocked" :model-value="activePage" @update:model-value="showPage" class="workspace" :class="{ 'navigation-hidden':isInstallationRequired }">
      <div v-if="!isInstallationRequired" class="workspace-navigation">
        <button class="workspace-wordmark" type="button" :aria-label='$t("Show Dark Spin credits")' @click="isCreditsOpen = true"><span>DARK</span><strong>SPIN</strong></button>
        <TabsList :aria-label='$t("Launcher pages")'>
            <TabsTrigger :value="launchPage" :disabled="luaConsole.isSelected">{{ $t("Launch") }}</TabsTrigger>
            <TabsTrigger value="config" :disabled="luaConsole.isSelected">{{ $t("Config") }}</TabsTrigger>
            <TabsTrigger v-if="luaConsole.isAvailable" value="lua">Lua</TabsTrigger>
        </TabsList>
        <Button variant="outline" class="report-button" type="button" :disabled="isReportBusy" @click="openReportComposer">{{ $t("SEND FEEDBACK") }}</Button>
        <div class="classic-server" :class="{ online:classicServerState === 'Online', offline:classicServerState === 'OFFLINE' }">
          <strong>{{ $t('SERVER STATUS') }}</strong>
          <span>{{ $t(classicServerState) }}</span>
        </div>
      </div>

      <section v-if="isInstallationRequired" class="onboarding-frame install-frame">
      <Card class="onboarding-card install-card">
        <p class="eyebrow">{{ $t("INSTALLATION CHECK") }}</p>
        <template v-if="!installation.isSteamInstalled">
          <h2>{{ $t("STEAM REQUIRED") }}</h2>
          <p class="onboarding-copy">{{ $t("Steam must be installed before DarkSpinner can locate and launch the required game demo.") }}</p>
          <div class="install-state error-state"><span></span><strong>{{ $t("STEAM NOT DETECTED") }}</strong><small>{{ $t("Install Steam, then retry the scan.") }}</small></div>
        </template>
        <template v-else-if="!installation.isGameInstalled">
          <h2>{{ $t("GAME DEMO REQUIRED") }}</h2>
          <p class="onboarding-copy">{{ $t("The required demo is not installed in any detected Steam library.") }}</p>
          <div class="install-state"><span></span><strong>{{ $t("STEAM READY") }}</strong><small>{{ $t("Open the install prompt, then refresh when Steam finishes.") }}</small></div>
        </template>
        <template v-else>
          <h2>{{ $t("FILES LOCATED") }}</h2>
          <p v-if="installation.canRelocate" class="onboarding-copy">{{ $t("DarkSpinner works from the game’s root folder. Allow it to copy this launcher beside the detected files, restart there, and close this copy.") }}</p>
          <p v-else class="onboarding-copy">{{ $t("DarkSpinner found the game, but automatic relocation is unavailable on this platform. Move this launcher beside the detected game folders, then restart it.") }}</p>
          <div class="install-state ready-state"><span></span><strong>{{ $t("INSTALLATION READY") }}</strong><small>{{ $t("No shipped game file will be replaced.") }}</small></div>
          <div v-if="installation.canRelocate" class="integration-options">
            <label><Checkbox v-model="isStartMenuShortcut" /><span><strong>{{ $t("START MENU SHORTCUT") }}</strong><small>{{ $t("Add Darkspinner to the Start menu") }}</small></span></label>
            <label><Checkbox v-model="isDesktopShortcut" /><span><strong>{{ $t("DESKTOP SHORTCUT") }}</strong><small>{{ $t("Add Darkspinner to the desktop.") }}</small></span></label>
            <label><Checkbox v-model="isSteamLaunch" /><span><strong>{{ $t("STEAM PLAY INTEGRATION") }}</strong><small>{{ $t("Make Steam's demo Play button open Darkspinner") }}</small></span></label>
          </div>
        </template>
        <p class="install-message">{{ $t(installation.message) }}</p>
        <div class="install-actions">
          <Button variant="default" type="button" v-if="installation.isSteamInstalled && !installation.isGameInstalled" class="onboarding-create" :disabled="isInstallationBusy" @click="openSteamInstall">{{ $t("OPEN STEAM INSTALL ") }}<span>&rsaquo;</span></Button>
          <Button variant="default" type="button" v-if="installation.canRelocate" class="onboarding-create" :disabled="isInstallationBusy" @click="relocateLauncher">{{ $t(isInstallationBusy ? 'RESTARTING...' : isIntegrationSelected ? 'INSTALL AND RESTART' : 'COPY AND RESTART') }} <span>&rsaquo;</span></Button>
          <Button variant="outline" type="button" class="onboarding-cancel" :size="installation.isSteamInstalled ? 'icon' : undefined" :disabled="isInstallationBusy" :aria-label="$t(installation.isSteamInstalled ? 'REFRESH' : 'RETRY SCAN')" :title="$t(installation.isSteamInstalled ? 'REFRESH' : 'RETRY SCAN')" @click="refreshInstallation"><RefreshCw v-if="installation.isSteamInstalled" :size="16" aria-hidden="true" /><template v-else>{{ $t('RETRY SCAN') }}</template></Button>
        </div>
      </Card>
    </section>

    <TabsContent v-else-if="activePage === 'lua'" value="lua" as-child><LuaPage ref="luaPage" @state="luaConsole = $event" /></TabsContent>
    <TabsContent v-else-if="activePage === 'remote'" value="remote" as-child><section class="command-frame launch-command-frame remote-command-frame">
      <RemoteControlPanel @renamed="refreshRemoteProfiles" @password-changed="remotePasswordChanged" ref="controlPanel" :profile="selectedRemoteProfile" :password="remotePassword" :is-shift-held="isShiftHeld" :is-deletion-disabled="isProfileActionDisabled || isRemoteBusy" @delete="requestRemoteProfileDelete" @interact="handleLauncherInteraction" @maintenance="remoteMaintenanceChanged" @password="remotePassword = $event" />
      <div class="launch-main">
        <Card class="bay launcher-bay">
          <div class="launch-pane">
            <div class="profile-core remote-profile-core">
              <LaunchCrogenitorPicker :is-shift-held="isShiftHeld" :profiles="launchProfiles" :selected-key="selectedLaunchKey" :is-creation-disabled="isBusy" :is-disabled="isRemoteBusy || (activePage === 'mod' && isModBusy)" :is-action-disabled="isProfileActionDisabled" :is-mod="activePage === 'mod'" @select="chooseLaunchProfile" @create="createLaunchProfile" @control-panel="activePage === 'remote' ? controlPanel?.open() : localControlPanel?.open()" @edit="modPage?.editProfile()" @reset-display="requestResetProfileDisplay(activePage === 'remote' ? selectedRemoteProfile : selectedProfileRecord)" @delete="activePage === 'remote' ? requestRemoteProfileDelete($event) : requestDeleteProfile()" />
              <div v-if="selectedRemoteProfile" class="launch-profile-summary">
                <div class="profile-info-card remote-profile-info-card" :aria-label="$t(`${selectedRemoteProfileLabel} remote profile summary`)">
                  <time v-if="profileCreateDate(selectedRemoteProfile)" class="profile-create-date" :datetime="selectedRemoteProfile.createDt">{{ $t(profileCreateDate(selectedRemoteProfile)) }}</time>
                  <div class="remote-profile-avatar">
                  <div class="selected-profile-avatar-frame">
                    <div class="selected-profile-avatar" :class="{ empty:!selectedRemoteProfileAvatar }">
                      <img v-if="selectedRemoteProfileAvatar" :src="selectedRemoteProfileAvatar" :alt="$t(`${selectedRemoteProfileLabel} Crogenitor photo`)">
                    </div>
                    <span class="profile-level-badge" :aria-label="$t(`Crogenitor level ${selectedRemoteProfile.crogenitorLevel}`)">{{ $t(selectedRemoteProfile.crogenitorLevel) }}</span>
                  </div>
                  <Button variant="ghost" class="remote-refresh-button" type="button" :disabled="isRemoteChecking || isRemoteBusy" :aria-busy="isRemoteChecking" :aria-label='$t("Refresh server connection")' :title="$t(isRemoteChecking ? 'Checking server…' : 'Refresh server connection')" @click="refreshRemoteChecks"><RefreshCw :size="14" aria-hidden="true" /></Button>
                  </div>
                  <div class="profile-info-content">
                    <div class="profile-info-heading"><small>{{ $t("REMOTE CROGENITOR") }}</small><strong>{{ selectedRemoteProfileLabel }}</strong></div>
                    <div class="profile-progress">
                      <span><small>{{ $t("CROGENITOR") }}</small><strong>{{ $t(selectedRemoteProfile.crogenitorLevel) }}</strong><em>{{ $t(selectedRemoteProfile.cumulativeXp) }} XP</em></span>
                      <span v-if="appliedTheme !== 'mission'"><small>{{ $t("PROGRESS") }}</small><strong>{{ $t(selectedRemoteCampaignLabel) }}</strong><em>{{ $t(selectedRemoteCampaignDetail) }}</em></span>
                      <span class="remote-profile-server"><small>{{ $t("SERVER") }}</small><strong>{{ selectedRemoteProfile.serverAddress }}</strong><em><RemoteConnection :connection="selectedRemoteCheck" :maintenance="selectedRemoteMaintenance" :is-checking="isRemoteChecking" :client-version="status.version" /></em></span>
                    </div>
                    <div v-if="!selectedRemoteProfile.isPasswordRemembered" class="remote-profile-password">
                      <label for="remote-profile-password">{{ $t("PASSWORD") }}</label>
                      <Input id="remote-profile-password" v-model="remotePassword" type="password" :placeholder='$t("ENTER PASSWORD")' autocomplete="current-password" :disabled="isRemoteBusy" :aria-invalid="!!remotePasswordValidation" :aria-describedby="remotePasswordValidation ? 'remote-profile-password-error' : undefined" @blur="isRemotePasswordTouched = true" @keyup.enter="launchRemote" />
                      <p v-if="remotePasswordValidation" id="remote-profile-password-error" class="remote-delete-error" role="alert">{{ $t(remotePasswordValidation) }}</p>
                      <label class="management-toggle remote-remember"><Checkbox v-model="isRemotePasswordRemembered" /><span><strong>{{ $t("REMEMBER PASSWORD") }}</strong></span></label>
                    </div>
                  </div>
                  <MissionTrack v-if="appliedTheme === 'mission'" :level="selectedRemoteCampaignLevel" />
                </div>
              </div>
              <div v-else class="remote-empty-state">
                <strong>{{ $t("NO REMOTE CROGENITOR") }}</strong>
                <small>{{ $t("Create one or sign into an existing account using + New.") }}</small>
              </div>
            </div>
          </div>
        </Card>
      </div>
    </section></TabsContent>

    <TabsContent v-else-if="activePage === 'config'" value="config" as-child><section class="management-frame config-frame">
      <Tabs v-model="configTab" :unmount-on-hide="false" class="config-tabs">
        <TabsList :aria-label='$t("Configuration sections")'>
          <TabsTrigger value="general">{{ $t("General") }}</TabsTrigger>
          <TabsTrigger value="skin">{{ $t("Skin") }}</TabsTrigger>
          <TabsTrigger value="server">{{ $t("Server") }}</TabsTrigger>
          <TabsTrigger value="advanced">{{ $t("Advanced") }}</TabsTrigger>
        </TabsList>
        <TabsContent value="general">
          <div class="config-general-grid">
            <Card class="management-card config-port-card">
              <label class="config-locale" for="config-launcher-locale"><strong>{{ $t("LAUNCHER LANGUAGE") }}<ConfigHelp text="Choose the language used by Darkspinner." /></strong></label>
              <Select v-model="configuredLauncherLocale" @update:model-value="saveLauncherLanguage" :disabled="isServerConfigurationBusy || !isLauncherLanguageLoaded">
                <SelectTrigger id="config-launcher-locale" class="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="locale in launcherLanguageConfiguration.locales" :key="locale.code" :value="locale.code">{{ locale.label }} — {{ locale.code }}</SelectItem>
                </SelectContent>
              </Select>
              <label class="config-locale config-game-language" for="config-client-locale"><strong>{{ $t("IN-GAME LANGUAGE") }}<ConfigHelp text="Choose the language used by the game on its next launch." /></strong></label>
              <Select v-model="configuredLocale" @update:model-value="saveGeneralConfiguration" :disabled="isServerConfigurationBusy">
                <SelectTrigger id="config-client-locale" class="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                <SelectItem v-for="locale in serverConfiguration.locales" :key="locale.code" :value="locale.code">{{ locale.label }} — {{ locale.code }}</SelectItem>
              </SelectContent>
              </Select>
              <label class="management-toggle config-skip-intro"><Checkbox :model-value="status.isIntroSkipped" :disabled="isBusy || isServerConfigurationBusy" @update:model-value="setSkipIntro" /><span><strong>{{ $t("SKIP INTRO MOVIES") }}<ConfigHelp text="Skip the opening movies when starting the game." /></strong></span></label>
              <template v-if="wineRunnerConfiguration.isSupported">
                <div class="config-wine-runner-heading">
                  <label class="config-locale" for="config-wine-runner"><strong>{{ $t("WINE RUNTIME") }}<ConfigHelp text="Choose which installed Wine runtime starts the game." /></strong></label>
                  <Button variant="outline" size="sm" type="button" :disabled="isWineRunnerBusy || isServerConfigurationBusy" @click="scanWineRunners">{{ $t(isWineRunnerBusy ? 'SCANNING...' : 'RESCAN') }}</Button>
                </div>
                <Select v-model="configuredWineRunner" @update:model-value="saveGeneralConfiguration" :disabled="isWineRunnerBusy || isServerConfigurationBusy">
                  <SelectTrigger id="config-wine-runner" class="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                  <SelectItem v-for="runner in wineRunnerConfiguration.runners" :key="runner.path || systemWineRunner" :value="runner.path || systemWineRunner" :title="$t(runner.path)">{{ $t(wineRunnerLabel(runner)) }}</SelectItem>
                </SelectContent>
                </Select>
              </template>
            </Card>
            <SporeConfiguration />
          </div>
          <p v-if="serverConfigurationError" class="management-message configuration-error" role="alert">{{ $t(serverConfigurationError) }}</p>
        </TabsContent>
        <TabsContent value="skin">
          <div class="config-general-grid">
            <Card class="management-card config-port-card">
              <label class="config-locale" for="config-launcher-skin"><strong>{{ $t("LAUNCHER SKIN") }}<ConfigHelp text="Game skins load artwork from your installed game." /></strong></label>
              <Select :model-value="skinTheme" :disabled="isSkinBusy || !isLauncherLanguageLoaded" @update:model-value="applyLauncherSkin">
                <SelectTrigger id="config-launcher-skin" class="w-full"><SelectValue /></SelectTrigger>
                <SelectContent position="item-aligned">
                  <SelectItem v-for="(label, key) in skinLabels" :key="key" :value="key">{{ $t(label) }}</SelectItem>
                </SelectContent>
              </Select>
              <small v-if="skinTheme === 'suggested'" class="mt-2">{{ $t("Currently suggested: {0}. Choose a specific skin to keep it across patches.", [suggestedSkinLabel]) }}</small>
              <small v-if="isSquadSkin" class="mt-2">{{ $t("Features a random hero from your active Local or Modded PvE squad. Select a portrait to switch heroes.") }}</small>
              <template v-if="artworkCount">
                <label class="config-locale" for="config-launcher-art"><strong>{{ $t("LAUNCHER ARTWORK") }}</strong></label>
                <Select :key="skinTheme" :model-value="configuredSkin" :disabled="isSkinBusy" @update:model-value="applyLauncherSkin">
                  <SelectTrigger id="config-launcher-art" class="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent position="item-aligned">
                    <SelectItem :value="skinTheme">{{ $t("Random on startup") }}</SelectItem>
                    <SelectItem v-for="number in artworkCount" :key="number" :value="skinTheme + '-' + number">
                      <span class="painting-preview" aria-hidden="true" :style="{ backgroundImage: 'var(--skin-' + skinTheme + number + ')' }"></span>
                      {{ $t("Artwork {0}", [number]) }}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </template>
              <p v-if="skinError" class="management-message configuration-error" role="alert">{{ $t(skinError) }}</p>
            </Card>
            <SkinScene v-model="featuredMember" :portraits="isSquadSkin ? squadPortraits : []" />
          </div>
        </TabsContent>
        <TabsContent value="server">
          <p v-if="launchPage === 'remote'" class="management-message">{{ $t("Server settings are only available for non-remote Crogenitors.") }}</p>
          <div v-else class="config-general-grid">
            <Card class="management-card config-port-card">
              <label for="config-server-port">{{ $t("PORT") }}<ConfigHelp text="Network port used by Darkspinner and your local game client." /></label>
              <Input id="config-server-port" v-model.number="configuredServerPort" @change="saveServerNetworkConfiguration" type="number" min="1" max="65534" inputmode="numeric" :disabled="!isServerConfigurationReady" />
              <p v-if="!status.isServerOnline" class="management-message">{{ $t("Server settings will be available when the local server is ready.") }}</p>
              <p v-if="serverConfigurationError" class="management-message configuration-error" role="alert">{{ $t(serverConfigurationError) }}</p>
            </Card>
            <Card class="management-card config-port-card">
              <label class="config-locale" for="config-campaign-bot-size"><strong>{{ $t("MATCHMAKING") }}<ConfigHelp text="Choose how many bots join your campaign party." /></strong></label>
              <Select v-model="configuredCampaignMatchmakingBotSize" @update:model-value="saveMatchmakingConfiguration" :disabled="!isServerConfigurationReady || !isMatchmakingConfigurationLoaded">
                <SelectTrigger id="config-campaign-bot-size" class="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="1">{{ $t("1 BOT") }}</SelectItem>
                  <SelectItem value="2">{{ $t("2 BOTS") }}</SelectItem>
                  <SelectItem value="3">{{ $t("3 BOTS") }}</SelectItem>
                </SelectContent>
              </Select>
              <label class="management-toggle"><Checkbox v-model="isConfiguredCampaignBotSquadMirroringEnabled" @update:model-value="saveMatchmakingConfiguration" :disabled="!isServerConfigurationReady || !isMatchmakingConfigurationLoaded" /><span><strong>{{ $t("USE SQUADS FOR BOTS") }}<ConfigHelp text="Use your other unlocked PvE squads as matchmaking bots." /></strong><small>{{ $t("Copy unused unlocked PvE squads into matchmaking bots.") }}</small></span></label>
            </Card>
          </div>
        </TabsContent>
        <TabsContent value="advanced">
          <div class="config-general-grid">
            <Card class="management-card config-port-card">
              <label class="management-toggle"><Checkbox :model-value="isAutoPatchEnabled" :disabled="!isAutomationConfigurationLoaded || isAutomationConfigurationBusy" @update:model-value="setAutoPatch" /><span><strong>{{ $t("AUTO PATCH") }}<ConfigHelp text="Apply available updates automatically when Darkspinner starts." /></strong></span></label>
              <label class="management-toggle"><Checkbox :model-value="isAutoLaunchEnabled" :disabled="!isAutomationConfigurationLoaded || isAutomationConfigurationBusy" @update:model-value="setAutoPlay" /><span><strong>{{ $t("AUTO PLAY") }}<ConfigHelp text="Launch your last selected Crogenitor automatically when ready." /></strong></span></label>
              <label class="config-locale" for="config-snapshot-mode"><strong>{{ $t("SYNC SNAPSHOT") }}<ConfigHelp text="Keep recent gameplay diagnostics for bug reports. Auto also captures detected sync problems." /></strong></label>
              <Select v-model="configuredSnapshotMode" @update:model-value="saveSnapshotConfiguration" :disabled="isServerConfigurationBusy">
                <SelectTrigger id="config-snapshot-mode" class="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                <SelectItem value="off">{{ $t("OFF — no rolling capture") }}</SelectItem>
                <SelectItem value="manual">{{ $t("MANUAL — capture for /ss dump") }}</SelectItem>
                <SelectItem value="auto">{{ $t("AUTO — capture and detect ordering anomalies") }}</SelectItem>
              </SelectContent>
              </Select>
              <label class="management-toggle"><Checkbox :model-value="status.isCinematicSkipped" :disabled="isBusy || isServerConfigurationBusy" @update:model-value="setSkipCinematic" /><span><strong>{{ $t("SKIP IN-GAME CINEMATICS") }}<ConfigHelp text="Skip supported story scenes during gameplay." /></strong></span></label>
              <label v-if="status.isElevatedLaunchSupported" class="management-toggle">
                <Checkbox :model-value="status.isElevatedLaunchAllowed" :disabled="isElevationPreferenceBusy" @update:model-value="saveElevationPreference" />
                <span><strong>{{ $t("ALLOW ADMINISTRATOR MODE") }}<ConfigHelp text="DarkSpinner normally runs with standard Windows permissions. Some setups may require administrator privileges, such as when Steam is installed in a folder that only administrators can access. This setting skips the warning on future administrator launches." /></strong></span>
              </label>
              <p v-if="elevationPreferenceError" class="management-message configuration-error" role="alert">{{ $t(elevationPreferenceError) }}</p>
              <p v-if="serverConfigurationError" class="management-message configuration-error" role="alert">{{ $t(serverConfigurationError) }}</p>
            </Card>
            <Card class="management-card shortcuts-card">
              <div class="integration-row">
                <div><strong>{{ $t("START MENU") }}<ConfigHelp text="Install or repair a Start menu shortcut for Darkspinner." /></strong><small>{{ $t("Personal Darkspinner shortcut") }}</small></div>
                <span :class="{ installed:integrationStatus.isStartMenuInstalled }">{{ $t(integrationStatus.isStartMenuInstalled ? 'INSTALLED' : 'NOT INSTALLED') }}</span>
                <Button variant="outline" type="button" :disabled="isManagementBusy || !integrationStatus.isManagementSupported" @click="repairIntegration('start-menu')">{{ $t(integrationStatus.isStartMenuInstalled ? 'REPAIR' : 'INSTALL') }}</Button>
                <Button v-if="integrationStatus.isStartMenuOwned" variant="outline" type="button" :disabled="isManagementBusy" @click="removeIntegration('start-menu')">{{ $t("DELETE") }}</Button>
              </div>
              <div class="integration-row">
                <div><strong>{{ $t("DESKTOP") }}<ConfigHelp text="Install or repair a desktop shortcut for Darkspinner." /></strong><small>{{ $t("Personal Darkspinner shortcut") }}</small></div>
                <span :class="{ installed:integrationStatus.isDesktopInstalled }">{{ $t(integrationStatus.isDesktopInstalled ? 'INSTALLED' : 'NOT INSTALLED') }}</span>
                <Button variant="outline" type="button" :disabled="isManagementBusy || !integrationStatus.isManagementSupported" @click="repairIntegration('desktop')">{{ $t(integrationStatus.isDesktopInstalled ? 'REPAIR' : 'INSTALL') }}</Button>
                <Button v-if="integrationStatus.isDesktopOwned" variant="outline" type="button" :disabled="isManagementBusy" @click="removeIntegration('desktop')">{{ $t("DELETE") }}</Button>
              </div>
              <div class="integration-row">
                <div><strong>{{ $t("STEAM PLAY") }}<ConfigHelp text="Start Darkspinner when launching Darkspore from Steam." /></strong><small>{{ $t("Route Steam launch through Darkspinner") }}</small></div>
                <span :class="{ installed:integrationStatus.isSteamLaunchInstalled }">{{ $t(integrationStatus.isSteamLaunchInstalled ? 'INSTALLED' : 'NOT INSTALLED') }}</span>
                <Button variant="outline" type="button" :disabled="isManagementBusy || !integrationStatus.isManagementSupported" @click="repairIntegration('steam')">{{ $t(integrationStatus.isSteamLaunchInstalled ? 'REPAIR' : 'INSTALL') }}</Button>
                <Button variant="outline" type="button" :disabled="isManagementBusy || !integrationStatus.isSteamLaunchInstalled" @click="removeIntegration('steam')">{{ $t("DELETE") }}</Button>
              </div>
              <p v-if="integrationStatus.error" class="management-message configuration-error" role="alert">{{ $t(integrationStatus.error) }}</p>
              <div class="shortcut-danger">
                <p><strong>{{ $t("UNINSTALL DARKSPINNER") }}<ConfigHelp text="Delete Darkspinner data and shortcuts while keeping the installed game." /></strong><small>{{ $t("Delete local runtime data and owned shortcuts while preserving the installed game.") }}</small></p>
                <Button variant="destructive" type="button" class="danger-confirm" :disabled="isManagementBusy" @click="isUninstallConfirmOpen = true">{{ $t("UNINSTALL") }}</Button>
              </div>
            </Card>
          </div>
        </TabsContent>
      </Tabs>
    </section></TabsContent>

    <TabsContent v-else-if="activePage === 'play'" value="play" as-child><section class="command-frame launch-command-frame">
      <SkinScene v-model="featuredMember" :portraits="isSquadSkin ? squadPortraits : []" />
      <RemoteControlPanel ref="localControlPanel" :profile="selectedProfileRecord" is-local :is-deletion-disabled="isProfileActionDisabled" @delete="requestDeleteProfile" @interact="handleLauncherInteraction" />
      <div class="launch-main">
        <Card class="bay launcher-bay">
          <div class="launch-pane">
            <div class="profile-core">
              <LaunchCrogenitorPicker :is-shift-held="isShiftHeld" :profiles="launchProfiles" :selected-key="selectedLaunchKey" :is-creation-disabled="isBusy" :is-disabled="isRemoteBusy || (activePage === 'mod' && isModBusy)" :is-action-disabled="isProfileActionDisabled" :is-mod="activePage === 'mod'" @select="chooseLaunchProfile" @create="createLaunchProfile" @control-panel="activePage === 'remote' ? controlPanel?.open() : localControlPanel?.open()" @edit="modPage?.editProfile()" @reset-display="requestResetProfileDisplay(activePage === 'remote' ? selectedRemoteProfile : selectedProfileRecord)" @delete="activePage === 'remote' ? requestRemoteProfileDelete($event) : requestDeleteProfile()" />
              <template v-if="profiles.length">
                <div class="launch-profile-summary">
                  <ProfileSummary v-if="selectedProfileRecord" :profile="selectedProfileRecord" :theme="appliedTheme" :portraits="squadPortraits" />
                </div>
              </template>
            </div>
          </div>
        </Card>
      </div>
    </section></TabsContent>


    <TabsContent v-if="!isInstallationRequired && !luaConsole.isSelected" v-show="activePage === 'mod'" value="mod" force-mount as-child><ModPage ref="modPage" :status="status" :is-active="activePage === 'mod'" @configure="configTab = 'general'; showPage('config')" @profiles="modProfiles = $event" @selection="selectedModProfile = $event" @busy="isModBusy = $event" @readiness="isModPlayReady = $event" @launch="activeClientRoute = 'mod'">
      <template #scene><SkinScene v-if="isSquadSkin" v-model="featuredMember" :portraits="squadPortraits" /></template>
      <template #summary="{ profile }"><ProfileSummary :profile="profile" :label="$t('MODDED CROGENITOR')" :theme="appliedTheme" :portraits="squadPortraits" /></template>
      <template #picker><LaunchCrogenitorPicker :is-shift-held="isShiftHeld" :profiles="launchProfiles" :selected-key="selectedLaunchKey" :is-creation-disabled="isBusy" :is-disabled="isRemoteBusy || (activePage === 'mod' && isModBusy)" :is-action-disabled="isProfileActionDisabled" :is-mod="activePage === 'mod'" @select="chooseLaunchProfile" @create="createLaunchProfile" @control-panel="activePage === 'remote' ? controlPanel?.open() : localControlPanel?.open()" @edit="modPage?.editProfile()" @reset-display="requestResetProfileDisplay(activePage === 'remote' ? selectedRemoteProfile : selectedProfileRecord)" @delete="activePage === 'remote' ? requestRemoteProfileDelete($event) : requestDeleteProfile()" /></template></ModPage></TabsContent>
    </Tabs>

    <footer v-if="!status.isStartupBlocked && !isInstallationRequired" class="launch-footer">
      <div class="launcher-dock">
        <div v-if="launcherFailure" class="launcher-failure" role="alert">
          <div class="launcher-failure-message"><p>{{ $t(launcherFailure) }}</p><a v-if="launcherHelpURL" class="launcher-support-link" :href="launcherHelpURL" target="_blank" rel="noopener noreferrer" @click.prevent="openLaunchHelp">{{ $t('Fang troubleshooting guide') }} · darkspin.net/support/fang/</a></div>
          <Button variant="outline" class="launcher-failure-copy" type="button" :class="{ copied:isLauncherFailureCopied }" :title="$t(isLauncherFailureCopied ? 'Status copied' : 'Copy status')" :aria-label="$t(isLauncherFailureCopied ? 'Status copied' : 'Copy status to clipboard')" @click="copyLauncherFailure">
            <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M5 4V2.75C5 1.78 5.78 1 6.75 1h5.5C13.22 1 14 1.78 14 2.75v7.5c0 .97-.78 1.75-1.75 1.75H11V6.75C11 5.23 9.77 4 8.25 4H5Zm-3 2.75C2 5.78 2.78 5 3.75 5h4.5C9.22 5 10 5.78 10 6.75v6.5c0 .97-.78 1.75-1.75 1.75h-4.5C2.78 15 2 14.22 2 13.25v-6.5Z"/></svg>
          </Button>
        </div>
        <div class="launcher-progress-row">
          <Button variant="ghost" class="footer-build" type="button" :title='$t("View changelog")' :aria-label='$t("View build changelog")' aria-haspopup="dialog" @click="openChangelog">{{ $t(status.version || '—') }}</Button>
          <Progress class="launcher-progress" :class="{ indeterminate:isLauncherProgressIndeterminate }" :model-value="isLauncherProgressIndeterminate ? null : launcherProgress" :aria-label="$t(launcherProgressLabel)" :title="$t(launcherProgressLabel)" />
          <div class="launcher-status-dots" :aria-label='$t("System readiness")'>
              <span v-for="row in statusRows" :key="row.label" tabindex="0" :class="{ ready:row.ready, error:!!row.error }" :aria-label="`${$t(row.label)}: ${$t(row.error || row.detail)}`" :data-tooltip="`${$t(row.label)}: ${$t(row.error || row.detail)}`"></span>
          </div>
        </div>
        <div class="launcher-control-row">
          <Button v-if="activePage === 'lua'" variant="outline" class="launcher-action patch-action" type="button" :disabled="!luaPage?.canStop" @click="luaPage?.stop()">{{ $t(luaPage?.isBusy ? 'WORKING...' : 'STOP SESSION') }}</Button>
          <Button v-else variant="outline" class="launcher-action patch-action" type="button" :disabled="isPatchCancelRequested || status.state === 'cancelling' || (!isPatchBusy && status.state !== 'cancelled' && (!status.isGameReady || status.isStartupBlocked))" @click="requestPatch">{{ $t(status.state === 'cancelling' || isPatchCancelRequested ? 'CANCELLING...' : isPatchBusy ? 'CANCEL' : 'PATCH') }}</Button>
          <div class="launcher-control-center">
            <div v-if="activePage === 'lua'" id="lua-scenario-picker"></div>
            <template v-else><div class="launcher-progress-status" :title="$t(launcherProgressLabel)">{{ $t(launcherProgressLabel) }}</div>
            </template>
          </div>
          <div class="launcher-play-group">
            <Button v-if="activePage === 'lua'" variant="destructive" class="launcher-action detach-action kill-detached-action" type="button" :disabled="!luaPage?.canKill" :title='$t("Terminate this scenario&#39;s owned clients and stop its server")' @click="luaPage?.kill()">{{ $t("KILL ALL") }}</Button>
            <Button v-if="activePage === 'lua'" variant="default" class="launcher-action play-action" type="button" :disabled="!luaPage?.canRun" @click="luaPage?.run()">{{ $t(luaPage?.isBusy ? 'WORKING...' : 'RUN') }}</Button>
            <template v-else>
			<Button variant="destructive" v-if="isAttachedKillVisible" class="launcher-action detach-action kill-detached-action" type="button" :disabled="isClientStopBusy" :title='$t("Close the active game client")' @click="stopActiveClient">{{ $t(isClientStopBusy ? 'CLOSING...' : 'KILL') }}</Button>
            <Button variant="outline" v-else-if="activeInterruptedMission" class="launcher-action detach-action mission-fresh" type="button" :disabled="!isHeaderPlayEnabled || isMissionChoiceBusy" :title='$t("Discard the interrupted deployment and start fresh")' @click="requestLaunch('fresh')">{{ $t(isMissionChoiceBusy ? 'STARTING...' : 'START FRESH') }}</Button>
            <Button variant="default" class="launcher-action play-action" type="button" :class="{ counting:isAutoLaunchCounting }" :disabled="activePage === 'mod' ? !isModPlayReady : activePage === 'config' || (!(activePage === 'play' && isShiftHeld ? isAdditionalLaunchReady : isHeaderPlayEnabled) && !isAutoLaunchCounting)" :title="$t(activePage === 'mod' ? 'Launch the selected modded Crogenitor' : dockPlayTitle)" @click="handlePlayButton($event)">{{ $t(isAutoLaunchCounting ? dockPlayLabel : activePage === 'mod' ? 'LAUNCH MODDED' : dockPlayLabel) }}</Button>
            </template>
          </div>
        </div>
      </div>
    </footer>


    <LauncherDialog @interact="handleLauncherInteraction" v-if="isCreatingProfile && !['remote','config','mod'].includes(activePage)" :is-dismissible="!isFirstRunOnboarding && !isProfileCreationBusy" @close="cancelProfileCreation">
      <div class="notice-card onboarding-card profile-creation-notice">
        <p v-if="isFirstRunOnboarding" class="eyebrow">{{ $t("FIRST CONTACT") }}</p>
        <DialogTitle as="h2">{{ $t(isFirstRunOnboarding ? 'CREATE YOUR CROGENITOR' : 'ADD A CROGENITOR') }}</DialogTitle>
        <p class="onboarding-copy">{{ $t("Choose the name used for this local Crogenitor.") }}</p>
        <label>{{ $t("CROGENITOR PHOTO") }}</label>
        <div v-if="profileAvatars.length" class="avatar-picker" role="radiogroup" :aria-label='$t("Crogenitor photo")'>
          <Button variant="outline" v-for="avatar in profileAvatars" :key="avatar.id" type="button" role="radio" :aria-checked="avatar.id === selectedAvatarId" :class="{ selected:avatar.id === selectedAvatarId }" @click="selectedAvatarId = avatar.id">
            <img :src="avatar.url" :alt="$t(`Crogenitor photo ${avatar.id}`)">
          </Button>
        </div>
        <div v-else class="avatar-preparing">{{ $t(status.avatarError ? 'CROGENITOR PHOTOS UNAVAILABLE' : 'RECOVERING CROGENITOR PHOTOS...') }}</div>
        <label for="onboarding-profile">{{ $t("CROGENITOR NAME") }}</label>
        <Input id="onboarding-profile" v-model="newProfileName" type="text" autofocus :placeholder='$t("ENTER NAME")' :maxlength="maximumProfileNameLength" pattern="[A-Za-z0-9]*" autocomplete="off" spellcheck="false" :disabled="isProfileCreationBusy" @keyup.enter="createProfile" />
        <p class="onboarding-rule">{{ $t("Use 1–20 letters or numbers.") }}</p>
        <label class="tutorial-skip"><Checkbox v-model="isTutorialSkipped" /><span><strong>{{ $t("SKIP TUTORIAL") }}</strong><small>{{ $t("Begin on the ship with tutorial progression, starter heroes, DNA, and reward gear already granted.") }}</small></span></label>
        <p v-if="isTutorialSkipped && !status.isContentReady" class="onboarding-rule waiting">{{ $t("The Crogenitor will be created now. Starter heroes and rewards will finish automatically when content preparation completes.") }}</p>
        <div class="onboarding-actions">
          <Button variant="outline" type="button" v-if="!isFirstRunOnboarding" class="onboarding-cancel" :disabled="isProfileCreationBusy" @click="cancelProfileCreation">{{ $t("CANCEL") }}</Button>
          <Button variant="default" type="button" class="onboarding-create" :disabled="isProfileCreationBusy || !isProfileCreationReady" @click="createProfile">
            {{ $t(isProfileCreationBusy ? 'CREATING...' : 'CREATE CROGENITOR') }} <span>&rsaquo;</span>
          </Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isRemoteRegistration" :is-dismissible="!isRemoteBusy" @close="cancelRemoteRegistration">
      <div class="notice-card onboarding-card profile-creation-notice remote-registration-notice">
        <p class="eyebrow">{{ $t("REMOTE CROGENITOR REGISTRATION") }}</p>
        <DialogTitle as="h2">{{ $t("ADD A CROGENITOR") }}</DialogTitle>
        <p class="onboarding-copy">{{ $t("Enter a server and credentials. If that account already exists, Darkspinner signs into it instead.") }}</p>
        <label for="remote-server">{{ $t("SERVER") }}</label>
        <div class="remote-registration-server">
          <Button variant="outline" type="button" :disabled="isRemoteBusy" @click="scanRemoteServers">{{ $t(isRemoteBusy ? 'SUGGESTING...' : 'SUGGEST') }}</Button>
          <Input id="remote-server" v-model="remoteServerAddress" type="text" :placeholder='$t("darkspin.local:42127")' autocomplete="off" spellcheck="false" :disabled="isRemoteBusy" @blur="refreshRemoteChecks" />
          <Button variant="outline" class="remote-registration-refresh" type="button" :disabled="!remoteServerAddress.trim() || isRemoteChecking || isRemoteBusy" :aria-busy="isRemoteChecking" :aria-label='$t("Refresh server connection")' :title="$t(isRemoteChecking ? 'Checking server…' : 'Refresh server connection')" @click="refreshRemoteChecks"><RefreshCw :size="16" aria-hidden="true" /></Button>
          <RemoteConnection :connection="selectedRemoteCheck" :maintenance="selectedRemoteMaintenance" :is-checking="isRemoteChecking" :client-version="status.version" />
        </div>
        <Select v-if="remoteServers.length" v-model:open="isRemoteServerMenuOpen" :model-value="remoteServerAddress" @update:model-value="chooseRemoteServerAddress" :disabled="isRemoteBusy">
                  <SelectTrigger class="profile-select-trigger" :aria-label='$t("Detected Darkspinner instances")'><SelectValue>{{ $t(selectedRemoteServer?.address || remoteServerAddress) }}</SelectValue></SelectTrigger>
                  <SelectContent>
                    <SelectItem v-for="server in remoteServers" :key="server.address" :value="server.address">
                      <span class="profile-option"><span><strong>{{ $t(server.address) }}</strong><small>{{ $t(server.serverVersion || 'Darkspin') }}</small></span></span>
                    </SelectItem>
                  </SelectContent>
                </Select>
        <label>{{ $t("CROGENITOR PHOTO") }}</label>
        <div class="avatar-picker" role="radiogroup" :aria-label='$t("Remote Crogenitor photo")'>
          <Button variant="outline" v-for="avatar in profileAvatars" :key="avatar.id" type="button" role="radio" :aria-checked="avatar.id === selectedAvatarId" :class="{ selected:avatar.id === selectedAvatarId }" @click="selectedAvatarId = avatar.id">
            <img :src="avatar.url" :alt="$t(`Crogenitor photo ${avatar.id}`)">
          </Button>
        </div>
        <label for="remote-identity">{{ $t("CROGENITOR NAME") }}</label>
        <Input id="remote-identity" v-model="remoteIdentity" type="text" :placeholder='$t("ENTER NAME")' pattern="[A-Za-z0-9]*" autocomplete="username" spellcheck="false" :disabled="isRemoteBusy" :aria-invalid="!!remoteUsernameValidation" :aria-describedby="remoteUsernameValidation ? 'remote-username-error' : undefined" @blur="isRemoteUsernameTouched = true" />
        <p v-if="remoteUsernameValidation" id="remote-username-error" class="remote-delete-error" role="alert">{{ $t(remoteUsernameValidation) }}</p>
        <label for="remote-password">{{ $t("PASSWORD") }}</label>
        <Input id="remote-password" v-model="remotePassword" type="password" :placeholder='$t("ENTER PASSWORD")' autocomplete="new-password" :disabled="isRemoteBusy" :aria-invalid="!!remotePasswordValidation" :aria-describedby="remotePasswordValidation ? 'remote-password-error' : undefined" @blur="isRemotePasswordTouched = true" @keyup.enter="submitRemoteAccount" />
        <p v-if="remotePasswordValidation" id="remote-password-error" class="remote-delete-error" role="alert">{{ $t(remotePasswordValidation) }}</p>
        <label class="tutorial-skip"><Checkbox v-model="isTutorialSkipped" :disabled="isRemoteBusy" /><span><strong>{{ $t("SKIP TUTORIAL") }}</strong><small>{{ $t("Begin on the ship with tutorial progression, starter heroes, DNA, and reward gear already granted.") }}</small></span></label>
        <label class="management-toggle remote-remember"><Checkbox v-model="isRemotePasswordRemembered" /><span><strong>{{ $t("REMEMBER PASSWORD") }}</strong><small>{{ $t("Store this password in darkspin/saves/remote.db on this computer.") }}</small></span></label>
        <p class="onboarding-rule">{{ $t(remoteMessage) }}</p>
        <div class="onboarding-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isRemoteBusy" @click="cancelRemoteRegistration">{{ $t("CANCEL") }}</Button>
          <Button variant="default" class="onboarding-create" type="button" :disabled="!isRemoteFormReady || !isRemoteConnectionReady || isRemoteBusy" @click="submitRemoteAccount">{{ $t(isRemoteBusy ? 'WORKING...' : 'REGISTER OR SIGN IN') }} <span>&rsaquo;</span></Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="longPathWarning" :is-dismissible="true" @close="longPathWarning = null">
      <div class="notice-card">
        <DialogTitle as="h2">{{ $t("LONG GAME FOLDER PATH") }}</DialogTitle>
        <p>{{ $t("The path to your game folder may be too long. Darkspore could crash when you save changes to a hero in the editor.") }}</p>
        <p>{{ longPathWarning.path }}</p>
        <p>{{ $t("We recommend moving the entire Darkspore folder to a shorter path, such as C:\\Darkspore, then running Darkspinner from there.") }}</p>
        <label class="management-toggle"><Checkbox v-model="isPathAcceptedAlways" /><span><strong>{{ $t("ALWAYS ACCEPT FOR THIS FOLDER") }}</strong></span></label>
        <div class="notice-actions">
          <Button variant="outline" type="button" @click="longPathWarning = null">{{ $t("CANCEL") }}</Button>
          <Button type="button" @click="acceptLongPath">{{ $t("PLAY ANYWAY") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isRunningGameConfirmOpen" :is-dismissible="!isRunningGameConfirmBusy" @close="isRunningGameConfirmOpen = false">
      <div class="notice-card">
        <p class="eyebrow">{{ $t("ACTIVE GAME SESSION") }}</p>
        <DialogTitle as="h2">{{ $t("REPLACE RUNNING CLIENT?") }}</DialogTitle>
        <p>{{ $t("The selected Crogenitor already owns a running client. Close only that Crogenitor's client before relaunching it, or keep the current session open.") }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isRunningGameConfirmBusy" @click="isRunningGameConfirmOpen = false">{{ $t("KEEP CURRENT CLIENT") }}</Button>
          <Button variant="destructive" class="danger-confirm" type="button" :disabled="isRunningGameConfirmBusy" @click="replaceRunningGame">{{ $t(isRunningGameConfirmBusy ? 'CLOSING...' : 'CLOSE & START SELECTED') }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="automaticClientReport" :is-dismissible="!automaticClientReport.isPreparing" @close="dismissAutomaticClientReport">
      <div class="notice-card report-notice">
        <DialogTitle as="h2">{{ $t(automaticClientReport.isCrash ? 'CLIENT CRASH DETECTED' : 'CLIENT FAILURE DETECTED') }}</DialogTitle>
        <p>{{ $t('The client closed unexpectedly. Dark Spin is working to prevent these failures. You can help developers investigate by sharing a report.') }}</p>
        <p>{{ automaticClientReport.message }}</p>
        <p>{{ $t('1. Create a GitHub issue describing what happened. If you cannot use GitHub, message Xackery on Discord or share the report in the Dark Spin Discord if you are comfortable doing so.') }}</p>
        <p>{{ $t('2. Attach every ZIP listed below. Darkspinner collected these logs automatically after the failure. Nothing was uploaded automatically.') }}</p>
        <p v-if="automaticClientReport.isPreparing" role="status">{{ $t('Collecting crash logs...') }}</p>
        <p v-else-if="automaticClientReport.error" role="alert">{{ $t('Automatic report creation failed. Use Send Feedback to try again, or share the failure message with the developers.') }}</p>
        <template v-else>
          <ul class="report-archives"><li v-for="name in automaticClientReport.result.names" :key="name"><Button variant="link" class="report-archive-link" type="button" :title='$t("Open report folder")' @click="openReportFolder">{{ name }}</Button></li></ul>
          <Button variant="outline" class="report-path" type="button" @click="openReportFolder">{{ automaticClientReport.result.directory }}</Button>
        </template>
        <div class="notice-actions">
          <Button variant="outline" type="button" :disabled="automaticClientReport.isPreparing" @click="dismissAutomaticClientReport">{{ $t('CLOSE') }}</Button>
          <Button variant="default" type="button" :disabled="automaticClientReport.isPreparing" @click="openAutomaticReportIssue">{{ $t('1. CREATE GITHUB ISSUE') }}</Button>
          <Button v-if="automaticClientReport.result.directory" variant="default" type="button" @click="openReportFolder">{{ $t('2. OPEN BUG FOLDER') }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-else-if="clientLoginFailure" :is-dismissible="true" @close="dismissClientLoginFailure">
      <div class="notice-card danger-notice">
        <p class="eyebrow">{{ $t("CONNECTION FAILED") }}</p>
        <DialogTitle as="h2">{{ $t("LOGIN COULD NOT FINISH") }}</DialogTitle>
        <p>{{ $t(clientLoginFailure) }}</p>
        <p>{{ $t("You can try connecting again from Darkspinner.") }}</p>
        <div class="notice-actions">
          <Button variant="outline" type="button" @click="dismissClientLoginFailure">{{ $t("CLOSE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-else-if="status.isStartupBlocked">
      <div class="notice-card danger-notice">
        <p class="eyebrow">{{ $t("PRIVILEGE CHECK") }}</p>
        <DialogTitle as="h2">{{ $t("RUNNING AS ADMINISTRATOR") }}</DialogTitle>
        <p>{{ $t("You started DarkSpinner as an administrator. Please exit and try running it as a standard user first. Only continue as administrator if your setup requires it, since doing so adds unnecessary risk in most cases.") }}</p>
        <p v-if="elevationPreferenceError" class="configuration-error" role="alert">{{ $t(elevationPreferenceError) }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isElevationPreferenceBusy" @click="Quit">{{ $t("EXIT DARKSPINNER") }}</Button>
          <Button variant="outline" type="button" :disabled="isElevationPreferenceBusy" @click="saveElevationPreference(true)">{{ $t("ACCEPT RISK AND CONTINUE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-else-if="launcherNotice">
      <div class="notice-card danger-notice">
        <p class="eyebrow">{{ $t("LAUNCHER ATTENTION REQUIRED") }}</p>
        <DialogTitle as="h2">{{ $t("SETUP COULD NOT FINISH") }}</DialogTitle>
        <p>{{ $t(launcherNotice) }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" @click="dismissLauncherNotice">{{ $t("CLOSE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isReportComposerOpen" :is-dismissible="!isReportBusy" @close="closeReportComposer">
      <div class="notice-card report-composer">
        <div class="report-composer-header">
          <p class="eyebrow">{{ $t("SEND FEEDBACK") }}</p>
          <details ref="reportActionsMenu" class="feedback-actions-menu">
            <summary :aria-label='$t("Feedback actions")'>{{ $t("ACTIONS ") }}<span aria-hidden="true">⌄</span></summary>
            <nav class="feedback-actions-list" :aria-label='$t("Feedback actions")'>
              <button type="button" @click="openReportFolder(); closeReportActionsMenu()">{{ $t("OPEN BUG FOLDER ↗") }}</button>
              <button type="button" @click="openMyReports(); closeReportActionsMenu()">{{ $t("MANAGE MY REPORTS ↗") }}</button>
              <button type="button" :disabled="isSnapshotCompactBusy" @click="compactSnapshots(); closeReportActionsMenu()">{{ $t(isSnapshotCompactBusy ? 'COMPACTING…' : isSnapshotCompactComplete ? 'COMPACT SNAPSHOTS ✓' : 'COMPACT SNAPSHOTS') }}</button>
              <div class="feedback-actions-divider"></div>
              <button type="button" @click="openSquadComposer">{{ $t("SEND SQUAD") }}</button>
            </nav>
          </details>
        </div>
        <p v-if="isSnapshotCompactComplete" class="report-share-message" role="status">{{ $t("Snapshot compaction completed.") }}</p>
        <p v-else-if="isSnapshotCompactBusy" class="report-share-message" role="status" aria-live="polite">{{ $t("Compacting snapshots…") }}</p>
        <p v-if="reportShareMessage" class="report-share-message" role="status">{{ $t(reportShareMessage) }}</p>
        <p class="eyebrow">{{ $t("LOCAL DIAGNOSTIC REPORT") }}</p>
        <DialogTitle as="h2">{{ $t("NAME THIS REPORT") }}</DialogTitle>
        <p>{{ $t("Give the report a short title. This title identifies the ZIP; add the full details when you create the GitHub issue.") }}</p>
        <form class="report-form" @submit.prevent="sendReport">
          <label for="report-title-input">{{ $t("TITLE") }}</label>
          <Input id="report-title-input" v-model="reportTitle" type="text" autocomplete="off" :placeholder='$t("Example: Revenant ability crashed the game")' :disabled="isReportBusy" />
          <div class="notice-actions">
            <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isReportBusy" @click="closeReportComposer">{{ $t("CANCEL") }}</Button>
            <Button variant="default" class="report-folder-button" type="submit" :disabled="!isReportReady">{{ $t(isReportBusy ? 'PREPARING...' : 'CREATE REPORT') }}</Button>
          </div>
        </form>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isSquadComposerOpen" :is-dismissible="!isSquadSnapshotBusy" @close="isSquadComposerOpen = false" :width="760">
      <div class="notice-card squad-composer">
        <p class="eyebrow">{{ $t("SEND FEEDBACK · SQUAD SNAPSHOT") }}</p>
        <DialogTitle as="h2">{{ $t("SEND SQUAD") }}</DialogTitle>
        <p>{{ $t("Select local Crogenitors to include. The JSON contains their saved squads, hero templates, levels and unlocks, stats, equipment, and saved appearance previews. It stays on your device until you copy it or open GitHub.") }}</p>
        <p class="squad-appearance-note">{{ $t("Saved preview images are included where available. Darkspinner profiles do not store the editable 3D body geometry.") }}</p>
        <fieldset class="squad-profile-options" :disabled="isSquadSnapshotBusy">
          <legend>{{ $t("LOCAL CROGENITORS") }}</legend>
          <label v-for="profile in profiles" :key="profile.loginName" class="squad-profile-option">
            <input type="checkbox" :checked="selectedSquadProfiles.includes(profile.loginName)" @change="changeSquadProfile(profile.loginName, $event)" />
            <img v-if="profile.avatarUrl" :src="profile.avatarUrl" alt="" />
            <span><strong>{{ profile.displayName }}</strong><small>{{ $t("CROGENITOR LEVEL ") }}{{ $t(profile.crogenitorLevel) }}</small></span>
          </label>
          <p v-if="profiles.length === 0" class="squad-empty-state">{{ $t("No local Crogenitors are available.") }}</p>
        </fieldset>
        <div v-if="isSquadSnapshotBusy" class="squad-snapshot-state" role="status" aria-live="polite">{{ $t("PREPARING SQUAD SNAPSHOT…") }}</div>
        <template v-else-if="squadSnapshotJSON">
          <div class="squad-snapshot-summary">{{ $t(selectedSquadProfiles.length === 1 ? '{0} CROGENITOR · {1} SQUADS · {2} KB' : '{0} CROGENITORS · {1} SQUADS · {2} KB', [selectedSquadProfiles.length, squadCount, (squadSnapshotByteLength / 1024).toFixed(1)]) }}</div>
          <label for="squad-snapshot-json">{{ $t("JSON PAYLOAD") }}</label>
          <textarea id="squad-snapshot-json" class="squad-json-preview" readonly :value="squadSnapshotJSON" :aria-label='$t("Generated Crogenitor squad snapshot JSON")'></textarea>
          <p v-if="isSquadSnapshotLarge" class="squad-snapshot-state">{{ $t("This snapshot may exceed GitHub’s issue text limit. Download it and attach the JSON file if pasting is rejected.") }}</p>
        </template>
        <p v-if="squadSnapshotMessage" class="report-share-message" role="status" aria-live="polite">{{ $t(squadSnapshotMessage) }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isSquadSnapshotBusy" @click="isSquadComposerOpen = false">{{ $t("CLOSE") }}</Button>
          <Button v-if="isSquadSnapshotReady" variant="outline" class="report-folder-button" type="button" @click="downloadSquadSnapshot">{{ $t("DOWNLOAD JSON") }}</Button>
          <Button variant="outline" class="report-folder-button" type="button" :disabled="!isSquadSnapshotReady" @click="copySquadSnapshot">{{ $t("COPY JSON") }}</Button>
          <Button variant="default" class="report-folder-button" type="button" :disabled="!isSquadSnapshotReady" @click="createSquadIssue">{{ $t("CREATE NEW ISSUE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="profilePendingDisplayReset" :is-dismissible="!isProfileDisplayResetBusy" @close="profilePendingDisplayReset = null">
      <div class="notice-card">
        <p class="eyebrow">{{ $t("DISPLAY SETTINGS") }}</p>
        <DialogTitle as="h2">{{ $t('RESET DISPLAY FOR {0}?', [profilePendingDisplayReset.displayName]) }}</DialogTitle>
        <p>{{ $t("This will change your profile to 720p windowed. Continue?") }}</p>
        <div class="notice-actions">
          <Button variant="outline" type="button" class="onboarding-cancel" :disabled="isProfileDisplayResetBusy" @click="profilePendingDisplayReset = null">{{ $t("CANCEL") }}</Button>
          <Button variant="default" type="button" :disabled="isProfileDisplayResetBusy" @click="resetProfileDisplay">{{ $t(isProfileDisplayResetBusy ? 'RESETTING...' : 'RESET DISPLAY') }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="profilePendingDelete" :is-dismissible="!isProfileDeletionBusy" @close="profilePendingDelete = null">
      <div class="notice-card danger-notice">
        <p class="eyebrow">{{ $t("DELETE CROGENITOR") }}</p>
        <DialogTitle as="h2">{{ $t('DELETE {0}?', [profilePendingDelete.displayName]) }}</DialogTitle>
        <p>{{ $t('Are you sure you want to delete the Crogenitor {0}?', [profilePendingDelete.displayName || profilePendingDelete.loginName]) }}</p>
        <div class="notice-actions">
          <Button variant="outline" type="button" class="onboarding-cancel" :disabled="isProfileDeletionBusy" @click="profilePendingDelete = null">{{ $t("KEEP CROGENITOR") }}</Button>
          <Button variant="destructive" type="button" class="danger-confirm" :disabled="isProfileDeletionBusy" @click="deleteProfile">{{ $t(isProfileDeletionBusy ? 'DELETING...' : 'DELETE') }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="remoteProfilePendingDelete" :is-dismissible="!isRemoteDeletionBusy" @close="cancelRemoteProfileDelete">
      <div class="notice-card danger-notice remote-delete-notice">
        <p class="eyebrow">{{ $t("REMOTE CROGENITOR") }}</p>
        <DialogTitle as="h2">{{ $t(remoteProfilePendingDelete.isLocalOnly ? 'LOCAL DELETE {0}?' : 'DELETE {0}?', [remoteProfilePendingDelete.displayName || remoteProfilePendingDelete.loginName]) }}</DialogTitle>
        <p>{{ $t('Are you sure you want to delete the Crogenitor {0}?', [remoteProfilePendingDelete.displayName || remoteProfilePendingDelete.loginName]) }}</p>
        <p v-if="remoteProfilePendingDelete.isLocalOnly">{{ $t('This deletes connection info locally only, but keeps server data intact.') }}</p>
        <div v-else class="remote-delete-password">
          <label for="remote-delete-password">{{ $t("PASSWORD") }}</label>
          <Input id="remote-delete-password" v-model="remoteDeletionPassword" type="password" autocomplete="current-password" :placeholder='$t("ENTER PASSWORD")' :disabled="isRemoteDeletionBusy" @keyup.enter="deleteRemoteProfile" />
          <small v-if="remoteProfilePendingDelete.isPasswordRemembered">{{ $t('Leave blank to use the saved password.') }}</small>
        </div>
        <p v-if="remoteDeletionError" class="remote-delete-error">{{ $t(remoteDeletionError) }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" :disabled="isRemoteDeletionBusy" @click="cancelRemoteProfileDelete">{{ $t("KEEP CROGENITOR") }}</Button>
          <Button variant="destructive" class="danger-confirm" type="button" :disabled="isRemoteDeletionBusy || (!remoteProfilePendingDelete.isLocalOnly && !remoteProfilePendingDelete.isPasswordRemembered && !remoteDeletionPassword)" @click="deleteRemoteProfile">{{ $t(isRemoteDeletionBusy ? 'DELETING...' : remoteProfilePendingDelete.isLocalOnly ? 'LOCAL DELETE' : 'DELETE REMOTELY') }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isCreditsOpen" :is-dismissible="true" @close="isCreditsOpen = false">
      <div class="notice-card credits-notice">
        <p class="eyebrow">{{ $t("CREDITS") }}</p>
        <DialogTitle class="sr-only">{{ $t("Dark Spin credits") }}</DialogTitle>
        <p><a class="credits-inline-link" href="https://darkspin.net" @click.prevent="BrowserOpenURL('https://darkspin.net')">{{ $t("Darkspin") }}</a>{{ $t(" was written with help from ChatGPT 5.6 Sol and 6.0 Astra and the following testers:") }}</p>
        <div class="credits-list" :aria-label='$t("Contributors")'>
          <Button variant="link" class="credits-link" type="button" @click="BrowserOpenURL('https://github.com/xackery/')">{{ $t("Xackery") }}</Button>
          <Button variant="link" class="credits-link" type="button" @click="BrowserOpenURL('https://github.com/Haminator69')">{{ $t("häminator") }}</Button>
          <Button variant="link" class="credits-link" type="button" @click="BrowserOpenURL('https://github.com/GravityLizard98')">GravityLizard</Button>
          <Button variant="link" class="credits-link" type="button" @click="BrowserOpenURL('https://github.com/Flameskid')">Flameskid</Button>
          <Button variant="link" class="credits-link" type="button" @click="BrowserOpenURL('https://github.com/xilit42')">xilit42</Button>
        </div>
        <img class="credits-image" src="https://darkspin.net/image/4.gif" alt="" loading="lazy" decoding="async" />
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" @click="isCreditsOpen = false">{{ $t("CLOSE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isChangelogOpen" :is-dismissible="true" @close="isChangelogOpen = false">
      <div class="notice-card changelog-notice">
        <p class="eyebrow">{{ $t("RELEASE HISTORY") }}</p>
        <DialogTitle as="h2">{{ $t("DARK SPIN ") }}{{ $t(status.version) }}</DialogTitle>
        <p v-if="isChangelogLoading" class="changelog-state">{{ $t("LOADING CHANGELOG...") }}</p>
        <p v-else-if="changelogError" class="changelog-state changelog-error">{{ $t(changelogError) }}</p>
        <pre v-else><template v-for="(segment, index) in changelogSegments" :key="index"><a v-if="segment.url" :href="segment.url" @click.prevent="BrowserOpenURL(segment.url)">{{ segment.text }}</a><template v-else>{{ segment.text }}</template></template></pre>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" @click="isChangelogOpen = false">{{ $t("CLOSE") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="reportResult" :is-dismissible="true" @close="reportResult = null">
      <div class="notice-card report-notice">
        <p class="eyebrow">{{ $t("DIAGNOSTIC ARCHIVE READY") }}</p>
        <DialogTitle as="h2">{{ $t("REPORT CREATED") }}</DialogTitle>
        <p>{{ $t(reportResult.names.length) }}{{ $t(" ZIP(s) contain all available Darkspinner and protocol logs, with each ZIP at most 25 MB. Nothing was uploaded automatically; review all parts before sharing them.") }}</p>
        <ul class="report-archives"><li v-for="name in reportResult.names" :key="name">{{ name }}</li></ul>
        <Button variant="outline" class="report-path" type="button" :title='$t("Open report folder")' @click="openReportFolder">{{ reportResult.directory }}</Button>
        <p class="report-count">{{ $t(reportResult.fileCount) }}{{ $t(" COMPLETE LOG FILES INCLUDED") }}</p>
        <p>{{ $t("Sign in to GitHub to create an issue with your report details. Then open the bug folder and attach every listed ZIP before submitting. Large logs may span numbered chunks; the ZIPs include reassembly instructions.") }}</p>
        <p v-if="reportIssueDraft.isLong">{{ $t("Your description is too long for a browser link. Create GitHub issue will copy the full report for you to paste into the issue.") }}</p>
        <p v-if="reportShareMessage" class="report-share-message" role="status">{{ $t(reportShareMessage) }}</p>
        <div class="notice-actions">
          <Button variant="outline" class="onboarding-cancel" type="button" @click="reportResult = null">{{ $t("CLOSE") }}</Button>
          <Button variant="default" class="report-folder-button" type="button" @click="openReportIssue">{{ $t("1. CREATE GITHUB ISSUE") }}</Button>
          <Button variant="default" class="report-folder-button" type="button" @click="openReportFolder">{{ $t("2. OPEN BUG FOLDER") }}</Button>
        </div>
      </div>
    </LauncherDialog>

    <LauncherDialog @interact="handleLauncherInteraction" v-if="isUninstallConfirmOpen" :is-dismissible="!isManagementBusy" @close="isUninstallConfirmOpen = false">
      <div class="notice-card danger-notice">
        <p class="eyebrow">{{ $t("IRREVERSIBLE ACTION") }}</p>
        <DialogTitle as="h2">{{ $t("UNINSTALL DARKSPINNER?") }}</DialogTitle>
        <p>{{ $t("This deletes Darkspinner, all local Crogenitors and runtime data, its shortcuts, and its owned Steam launch integration. The original game installation remains intact.") }}</p>
        <div class="notice-actions">
          <Button variant="outline" type="button" class="onboarding-cancel" :disabled="isManagementBusy" @click="isUninstallConfirmOpen = false">{{ $t("CANCEL") }}</Button>
          <Button variant="destructive" type="button" class="danger-confirm" :disabled="isManagementBusy" @click="uninstallDarkspinner">{{ $t(isManagementBusy ? 'UNINSTALLING...' : 'UNINSTALL PERMANENTLY') }}</Button>
        </div>
      </div>
    </LauncherDialog>

  </main>
</template>
