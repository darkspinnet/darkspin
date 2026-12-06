---Build-103 Mutation Agent death/deletion evidence for #233.
---Collection completion never asserts native deletion count or transport deduplication.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial

local function actor(world, objectID)
    for _, npc in ipairs(world.npcs) do
        if npc.object_id == objectID then return npc end
    end
end

function Trial:log(message)
    check(scenario.Log(string.format("DELETE_DRIFT t=%.3f phase=%s object=%d %s",
        scenario.Time(), self.phase, self.object_id or 0, message)))
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native, pin = probe.gameplay_state, self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id
        or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id
        or world.game_id ~= pin.game_id or world.peer_generation ~= pin.peer_generation
        or world.transport_generation ~= pin.transport_generation or world.zone_generation ~= pin.zone_generation
        or world.hero.object_id ~= pin.hero_id or world.hero.noun ~= pin.hero_noun
        or not probe.is_processed or probe.pid ~= pin.pid or probe.instance_id ~= pin.instance_id
        or native == nil or not native.is_available or not native.is_world_active or native.position == nil
        or native.controlled_handle ~= pin.controlled_handle then
        error("owned client/world/hero identity or native observation changed; no replay")
    end
    if self.frame ~= nil and native.frame_sequence < self.frame then
        error("native frame sequence moved backward")
    end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time() - self.frame_at > 2000 then error("native gameplay frame stopped advancing") end
    if world.is_npc_truncated then error("bounded NPC observation truncated; absence is inconclusive") end
    local npc = actor(world, self.object_id)
    if npc ~= nil and npc.noun:lower() ~= "mutationagent.noun" then
        error("object ID was reused for another noun")
    end
    self:log(string.format("frame=%d server_at=%s hero=%d hp=%s dead=%s published=%s mutation=%s",
        native.frame_sequence, world.captured_at, world.hero.object_id,
        tostring(npc and npc.hit_point), tostring(npc and npc.is_dead),
        tostring(npc and npc.is_published), tostring(npc and npc.mutation_phase)))
    return npc, world
end

function Trial:capture(label)
    self:read()
    local capture = must(self.client.Diagnostics:Capture("delete-" .. label))
    self:log("manifest=" .. capture.manifest_path)
    self:read()
end

function Trial:combat()
    self.phase = "normal-combat"
    local spawn = must(self.client.World:Spawn("MutationAgent.Noun"))
    self.object_id = spawn.object_id
    if not spawn.is_published or self.object_id == 0 or spawn.game_id ~= self.pin.game_id
        or spawn.peer_generation ~= self.pin.peer_generation
        or spawn.transport_generation ~= self.pin.transport_generation
        or spawn.zone_generation ~= self.pin.zone_generation then
        error("normal Mutation Agent spawn lacks correlated publication")
    end
    self:log("spawn_request=" .. spawn.request_id .. " client_build=103 target; original_report_object=192")
    local npc = self:read()
    if npc == nil or npc.is_dead or not npc.is_published then
        error("normal Mutation Agent was not observed alive before combat")
    end
    self:capture("normal-before")
    local isDeathObserved = false
    for attack = 1, 12 do
        npc = self:read()
        if npc and npc.is_dead then isDeathObserved = true; break end
        if npc == nil or not npc.is_published then
            error("Mutation Agent disappeared without independently observed combat death")
        end
        local beforeHP = npc.hit_point
        local aim = {x=npc.position.x, y=npc.position.y, z=npc.position.z+0.3}
        self:log(string.format("attack=%d before_hp=%.5f aim=%.5f,%.5f,%.5f",
            attack, beforeHP, aim.x, aim.y, aim.z))
        local input = must(self.client.World:Hold(aim, 150))
        if not input.is_processed or not input.gameplay_click
            or not input.gameplay_click.is_press_poll_observed
            or not input.gameplay_click.is_release_poll_observed then
            error("native attack receipt incomplete; no replay")
        end
        local deadline, hasDamage = scenario.Time()+4000, false
        repeat
            npc = self:read()
            if npc and npc.is_dead then isDeathObserved = true; hasDamage = true; break end
            if npc == nil or not npc.is_published then
                error("Mutation Agent disappeared before a dead combat state was observed")
            end
            if npc.hit_point < beforeHP then hasDamage = true; break end
            check(scenario.Sleep(50))
        until scenario.Time() >= deadline
        if not hasDamage then error("attack produced no independently observed damage; no replay") end
        if isDeathObserved then break end
    end
    if not isDeathObserved then error("Mutation Agent survived twelve confirmed damage inputs") end
    self:log("normal_combat_death_observed=true; semantic/native deletion count requires trace correlation")
    self:capture("normal-death")
    self.phase = "normal-settle"
    local deadline, isUnpublished = scenario.Time()+8000, false
    repeat
        npc = self:read()
        if npc == nil or not npc.is_published then isUnpublished = true end
        if npc and not npc.is_dead then error("dead Mutation Agent returned to a living state") end
        check(scenario.Sleep(200))
    until scenario.Time() >= deadline
    self:capture("normal-settled")
    if not isUnpublished then error("normal combat death never reached server unpublication") end
    self:log("server_unpublication_observed=true; compare creation/death/callback/delete IDs and native dispatch records")
end

function Trial:retirement()
    self.phase, self.object_id = "controlled-retirement", 0
    local catalog = must(self.client.World:NPCCatalog())
    local entry
    for _, candidate in ipairs(catalog.entries) do
        if candidate.noun:lower() == "mutationagent.noun" then entry = candidate; break end
    end
    if entry == nil or not entry.is_staging_supported then
        self:log("INCONCLUSIVE controlled retirement: exact MutationAgent.Noun has no supported controlled-staging producer")
        return
    end
    local controlled = must(self.client.World:SpawnControlledNPC(entry.noun))
    self.object_id = controlled.ObjectID
    local initial = must(controlled:Snapshot())
    if not initial.is_available or initial.is_ai_enabled or initial.is_dead then
        error("retirement comparison requires a living AI-off exact Mutation Agent")
    end
    self:capture("retire-before")
    local receipt = must(controlled:Retire())
    self:log("retire_request=" .. receipt.request_id .. " completed=" .. tostring(receipt.is_completed))
    if not receipt.is_completed then error("controlled retirement did not complete; no replay") end
    check(scenario.Sleep(3000))
    self:capture("retire-settled")
end

local function collect(trial)
    trial:combat()
    trial:retirement()
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-delete",
        hero_nouns={709733043,3376462303,185979955}, chain_progression=1,
        equipped_parts={
            {squad_category="pve",hero_index=0,rigblock_asset_id=265,level=100,rarity=0},
            {squad_category="pve",hero_index=0,rigblock_asset_id=515,level=100,rarity=0},
        }}))
    local client = must(profile:Launch({client_id="drift-delete",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    local world = must(client.World:Ready())
    local probe = must(client.World:SnapshotNative())
    local native = probe.gameplay_state
    if native == nil or not native.is_available or native.controlled_handle == nil then
        error("native controlled hero unavailable before deletion trial")
    end
    local trial = setmetatable({client=client,phase="setup",object_id=0,pin={
        pid=client.PID,instance_id=client.InstanceID,user_id=world.user_id,game_id=world.game_id,
        peer_generation=world.peer_generation,transport_generation=world.transport_generation,
        zone_generation=world.zone_generation,hero_id=world.hero.object_id,hero_noun=world.hero.noun,
        controlled_handle=native.controlled_handle}}, Trial)
    trial:log(string.format("pid=%d instance=%s user=%d game=%d peer=%d transport=%d zone=%d hero=%d handle=%d",
        client.PID,client.InstanceID,world.user_id,world.game_id,world.peer_generation,
        world.transport_generation,world.zone_generation,world.hero.object_id,native.controlled_handle))
    local isComplete, failure = pcall(collect, trial)
    if not isComplete then
        local capture, captureError = client.Diagnostics:Capture("delete-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
    trial:log("COLLECTION_COMPLETE; root must classify server semantic deletion versus native deletion and transport retransmission; no discrepancy pass asserted")
end
