---#195 ZIP34539564: real native Sleeping Cloud lifecycle collection, build103.
---Canonical Tork Gamma isolates the shared ability; original report used Delta.
---Chunk398/resource14341 SHA256 fa0c17925d8d59177b1d99f7cbaaf9aa2c5309e03885f42e314e338dd45ecaab.
---Raw target modifier handles/animations/events, not dispatch, settle the outcome.
local must,check = scenario.Must,scenario.Check
local Trial = {}
Trial.__index = Trial
local heroNoun,abilityID = 308338531,3124235417
local targetNoun = "CryosBasicLightningMelee_2.Noun"

local function point(p)
    return p and string.format("%.5f,%.5f,%.5f",p.x,p.y,p.z) or "unavailable"
end

local function distance(a,b)
    local x,y = a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end

function Trial:log(message)
    check(scenario.Log(string.format("SLEEPING_CLOUD t=%.3f branch=%s %s",
        scenario.Time(),self.branch or "setup",message)))
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native,pin = probe.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id
        or world.user_id ~= pin.user_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= heroNoun or not probe.is_processed or probe.pid ~= pin.pid
        or probe.instance_id ~= pin.instance_id or not native or not native.is_available
        or not native.is_world_active or not native.is_rig_ready or not native.position
        or native.controlled_handle ~= pin.handle then
        error("Sleeping Cloud owned process/hero/native lifetime changed; no replay")
    end
    if self.frame and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native frame stopped advancing") end
    if self.target then
        local target = must(self.target:Snapshot())
        local identity = target.identity
        if not target.is_available or target.pid ~= pin.pid or target.instance_id ~= pin.instance_id
            or not identity or identity.object_id ~= self.target.ObjectID or identity.user_id ~= pin.user_id
            or identity.game_id ~= pin.game_id or identity.peer_generation ~= pin.peer_generation
            or identity.transport_generation ~= pin.transport_generation or identity.zone_generation ~= pin.zone_generation
            or target.is_ai_enabled ~= self.is_target_ai_enabled or target.is_dead or target.hit_point <= 0 then
            error("Sleeping Cloud exact living target/AI identity unavailable")
        end
        self.target_state = target
    end
    if not self.logged_at or scenario.Time()-self.logged_at >= 750 then
        self.logged_at = scenario.Time()
        self:log("server_at=" .. world.captured_at .. " frame=" .. native.frame_sequence
            .. " owner=" .. pin.hero_id .. " native=" .. point(native.position)
            .. " sampled=" .. point(world.hero.is_movement_available and world.hero.movement_position or nil)
            .. " hero_hp=" .. world.hero.hit_point .. " target=" .. tostring(self.target and self.target.ObjectID)
            .. " target_server=" .. point(self.target_state and self.target_state.position)
            .. " target_hp=" .. tostring(self.target_state and self.target_state.hit_point))
    end
    return world,native
end

function Trial:capture(label)
    self:read()
    local result = must(self.client.Diagnostics:Capture("sleep-" .. label))
    if not result.snapshot or not result.snapshot.is_complete then error("Sleeping Cloud raw capture incomplete") end
    self:log("capture=" .. label .. " request=" .. result.snapshot.request
        .. " state_at=" .. result.snapshot.state_captured_at .. " manifest=" .. result.manifest_path
        .. "; native target lifetime/modifier create-delete/animation require raw correlation")
end

function Trial:waitUntil(deadline)
    repeat
        local world,native = self:read()
        if scenario.Time() >= deadline then return world,native end
        check(scenario.Sleep(125))
    until false
end

function Trial:gate(native)
    local gate = native.input_gate
    if not gate or not gate.is_available or gate.controlled_handle ~= native.controlled_handle
        or gate.frame_sequence ~= native.frame_sequence or gate.owner_thread_id ~= native.owner_thread_id
        or not gate.is_client_attribute_cache or not gate.hit_point or gate.hit_point <= 0
        or not gate.immobilized or not gate.rooted then return nil end
    return gate
end

function Trial:waitReady()
    local deadline = scenario.Time()+10000
    repeat
        local world,native = self:read()
        local gate = self:gate(native)
        if gate and gate.immobilized <= 0 and gate.rooted <= 0 and gate.active_definition == 0
            and gate.response_definition == 0 and gate.queued_definition == 0
            and gate.pending_movement_active == 0 then
            self:log("necessary_native_input_operands_clear=true frame=" .. native.frame_sequence
                .. " sample_tick=" .. gate.sampled_tick_ms .. "; modifier admission unobserved; actual action still required")
            return world,native
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    error("unsupported prerequisite: necessary native input operands not observed clear; no input submitted")
end

function Trial:stage()
    local world,native = self:waitReady()
    local ability = world.ability
    local window = must(self.client.UI:InspectWindow()).window
    if not ability or ability.creature_noun ~= heroNoun or ability.ability_id ~= abilityID
        or ability.ability_asset ~= "SleepingCloud" or not window or window.width ~= 1280 or window.height ~= 720 then
        error("unsupported prerequisite: exact Tork Gamma SpecialTwo/native hotbar metadata unavailable")
    end
    if not world.hero.is_movement_available or not world.hero.movement_position
        or distance(world.hero.movement_position,native.position) > .75 then
        error("unsupported prerequisite: fresh native/sample hero XY agreement unavailable")
    end
    local origin = world.hero.movement_position
    self.target = must(self.client.World:SpawnControlledNPC(targetNoun))
    self.is_target_ai_enabled = false
    self:read()
    local target = self.target_state
    local path = must(self.client.World:Path(origin,target.position))
    if target.is_fixture or distance(origin,target.position) > 5.5 or not path.is_available
        or not path.is_complete or path.is_truncated then
        error("unsupported prerequisite: nearby living non-fixture victim on connected mesh unavailable")
    end
    self.target_hp = target.hit_point
    self:log("target_receipt object=" .. self.target.ObjectID .. " noun=" .. targetNoun
        .. " server=" .. point(target.position) .. " hp=" .. target.hit_point
        .. " intended_cloud_radius=7; independent native pose and sleep eligibility remain raw prerequisites")
    for _,axis in ipairs({{x=-1,y=0},{x=0,y=1},{x=0,y=-1},{x=1,y=0}}) do
        local requested = {x=origin.x+axis.x*8,y=origin.y+axis.y*8,z=origin.z}
        local route = must(self.client.World:Path(origin,requested))
        if route.is_available and route.is_complete and not route.is_truncated and route.goal
            and distance(route.goal.position,requested) < .5 then
            local projection = must(self.client.World:Project(route.goal.position)).projection
            if projection and projection.is_available and projection.is_on_screen then
                self.walk_goal = route.goal.position; break
            end
        end
    end
    local enabled = must(self.target:SetAI(true))
    if not enabled.is_completed or not enabled.is_response_committed then error("target AI transition unknown; no replay") end
    self.is_target_ai_enabled = true
    self:capture("before-baseline")
end

function Trial:cast()
    local world,native = self:waitReady()
    if distance(native.position,self.target_state.position) > 6 then
        error("unsupported prerequisite: victim not near the intended cloud before native input")
    end
    local previous = world.ability.last_dispatch and world.ability.last_dispatch.revision or 0
    local aim = self.target_state.position
    aim = {x=aim.x,y=aim.y,z=aim.z+1.5}
    local projection = must(self.client.World:Project(aim)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then
        error("unsupported prerequisite: native cloud aim not on screen")
    end
    self:log("input_begin slot=special_two ability=3124235417 expected_asset=SleepingCloud previous_revision="
        .. previous .. " target=" .. self.target.ObjectID .. " aim=" .. point(aim))
    local startedAt = scenario.Time()
    local button = must(self.client.UI:Click(575,655))
    if not button.is_processed then error("Sleeping Cloud hotbar edge unknown; no replay") end
    check(scenario.Sleep(150))
    local click = must(self.client.World:Click(aim))
    if not click.is_processed or not click.gameplay_click or not click.gameplay_click.is_press_poll_observed
        or not click.gameplay_click.is_release_poll_observed then error("Sleeping Cloud aim polls unknown; no replay") end
    local deadline = scenario.Time()+5000
    repeat
        world,native = self:read()
        local dispatch = world.ability.last_dispatch
        if dispatch and dispatch.revision > previous then
            if dispatch.revision ~= previous+1 or dispatch.actor_object_id ~= self.pin.hero_id
                or dispatch.ability_id ~= abilityID or dispatch.ability_asset ~= "SleepingCloud"
                or dispatch.slot ~= "special_two" then error("unexpected semantic action after cloud input; no replay") end
            self:log("dispatch revision=" .. dispatch.revision .. " at=" .. dispatch.at
                .. " target=" .. dispatch.target_object_id .. "; not sleep/hit/rendering proof")
            return {requested_at=startedAt,observed_at=scenario.Time(),dispatch=dispatch}
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    error("Sleeping Cloud exact dispatch unobserved; no replay")
end

function Trial:casterWalk(cast)
    if not self.walk_goal then self:log("UNSUPPORTED caster_action: no bounded connected on-screen ground route"); return end
    local deadline = cast.requested_at+4500
    local world,native,gate
    repeat
        world,native = self:read()
        gate = self:gate(native)
        if gate and gate.immobilized <= 0 and gate.rooted <= 0 and gate.pending_movement_active == 0 then break end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    if scenario.Time() >= deadline or not gate or gate.immobilized > 0 or gate.rooted > 0 then
        self:log("UNSUPPORTED caster_action: native necessary movement operands not clear inside active cloud; no input submitted"); return
    end
    local before = {x=native.position.x,y=native.position.y,z=native.position.z}
    local projection = must(self.client.World:Project(self.walk_goal)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then
        self:log("UNSUPPORTED caster_action: prepared ordinary ground point no longer visible"); return
    end
    self:log("caster_walk_attempt elapsed_from_input_ms=" .. scenario.Time()-cast.requested_at
        .. " active_definition=" .. tostring(gate.active_definition) .. " goal=" .. point(self.walk_goal)
        .. "; intentional normal input during cloud, no native method/getter or status injection")
    local receipt = must(self.client.World:Click(self.walk_goal))
    local input = receipt.gameplay_click
    if not receipt.is_processed or not input or not input.is_press_poll_observed or not input.is_release_poll_observed then
        error("caster walk input outcome unknown; no replay")
    end
    self:log("caster_walk_receipt ground=" .. tostring(input.is_native_ground_query_success)
        .. " retained_handle=" .. tostring(input.retained_handle) .. " chosen=" .. point(input.chosen_ground_point))
    local moved = false
    repeat
        world,native = self:read()
        if world.hero.is_movement_available and distance(native.position,before) >= 1
            and distance(world.hero.movement_position,before) >= 1 then moved=true; break end
        check(scenario.Sleep(125))
    until scenario.Time() >= cast.requested_at+6000
    self:log("caster_action_native_motion_observed=" .. tostring(moved)
        .. "; correlate admitted goal plus exact cloud/modifier deletion; refused input is not StartedNewAction proof")
end

function Trial:run()
    self:stage()
    self.branch = "no-target-damage-natural-expiry"
    local first = self:cast()
    self:waitUntil(first.observed_at+1000)
    self:capture("baseline-during")
    self:waitUntil(first.observed_at+6500)
    self:capture("baseline-after-authored-six-seconds")
    self:log("baseline_target_hp_delta=" .. self.target_state.hit_point-self.target_hp
        .. "; classify exact sleep modifier/animation and6s retirement from raw clocks, not capture duration")
    self:waitUntil(first.observed_at+12000) -- Authored cooldown, no reset or timing alteration.
    self.branch = "separate-caster-action"
    self:capture("before-caster-action")
    local second = self:cast()
    self:waitUntil(second.observed_at+1000)
    self:casterWalk(second)
    self:capture("caster-action-window")
    self:waitUntil(second.observed_at+6500)
    self:capture("caster-action-after")
    self:log("UNSUPPORTED independent_non_DOT_damage_branch: this single owner has Sprout basic; its own new action retires the cloud before damage. A separate legitimate teammate is required; no synthetic damage/status or conflated damage-break pass")
    self:log("COLLECTION_COMPLETE outcome=native_raw_analysis_pending; identify target native lifetime and per-target ModifierID create/delete, sleep/wake animation, actual damage and caster/cloud deadlines. Six-second cleanup is authored; no historical Delta loadout parity claim")
    must(self.target:SetAI(false))
    self.is_target_ai_enabled = false
    must(self.target:Retire())
    self.target = nil
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-sleeping-cloud",hero_nouns={heroNoun,185979955,117394854},chain_progression=1}))
    local client = must(profile:Launch({client_id="drift-sleeping-cloud",launch_mode="normal",timeout_ms=90000}))
    must(client:Login()); must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation)); must(client.Mission:Enter(1))
    local world = must(client.World:Ready())
    local native = must(client.World:SnapshotNative()).gameplay_state
    if not native or not native.position or not native.controlled_handle or world.hero.noun ~= heroNoun then
        error("initial native Tork Gamma unavailable")
    end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000,mana_point=world.hero.maximum_mana_point}))
    local trial = setmetatable({client=client,pin={pid=client.PID,instance_id=client.InstanceID,user_id=world.user_id,
        game_id=world.game_id,peer_generation=world.peer_generation,transport_generation=world.transport_generation,
        zone_generation=world.zone_generation,hero_id=world.hero.object_id,handle=native.controlled_handle}},Trial)
    local complete,failure = pcall(Trial.run,trial)
    if not complete then
        local capture,captureError = client.Diagnostics:Capture("sleep-failed")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end
