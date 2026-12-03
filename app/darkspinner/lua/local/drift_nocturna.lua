---Build103 normal Nocturna2 ambient marker probe; no NPC spawn/control or recipe forcing.
local must,check = scenario.Must,scenario.Check
local Trial = {}
Trial.__index = Trial
local locusID = 488640336
local markerSet = "nocturna_2_AI_Spike_8c.Markerset"
local nativeAnchor = {x=466.0481,y=243.4489,z=30.088}
local badAnchor = {x=391.9693298,y=325.4049072,z=15.7550144}
local function point(p)
    if p == nil then return "unavailable" end
    return string.format("%.6f,%.6f,%.6f",p.x,p.y,p.z)
end
local function distance(a,b)
    local x,y = a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end
function Trial:log(message)
    check(scenario.Log(string.format("NOCTURNA_DRIFT t=%.3f phase=%s %s",scenario.Time(),self.phase,message)))
end
function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native,pin = receipt.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id or world.pid ~= pin.pid
        or world.instance_id ~= pin.instance_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= pin.hero_noun or not receipt.is_processed or receipt.pid ~= pin.pid
        or receipt.instance_id ~= pin.instance_id or native == nil or not native.is_available
        or not native.is_world_active or native.position == nil or native.controlled_handle ~= pin.handle then
        error("owned hero/gameplay epoch or native observation changed; no replay")
    end
    if native.frame_sequence < self.frame then error("native frame moved backward") end
    if native.frame_sequence ~= self.frame then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2500 then error("native frame not advancing; observation unavailable") end
    self:log(string.format("server_at=%s frame=%d tick=%d owner=%d native=%s server=%s mesh=%s hp=%.3f npc_total=%d npc_truncated=%s",
        world.captured_at,native.frame_sequence,receipt.completed_tick_ms,pin.hero_id,point(native.position),
        point(world.hero.position),point(world.hero.movement_position),world.hero.hit_point,
        world.npc_total,tostring(world.is_npc_truncated)))
    return world,native
end
function Trial:scan(world)
    local found,inventoryCount = false,0
    for _,npc in ipairs(world.npcs) do
        if npc.locus_id == nil or npc.marker_set_name == nil then
            error("scenario build lacks NPC plan provenance fields; no coordinate-based identity fallback")
        end
        if not self.has_logged_inventory and not npc.is_fixture and inventoryCount < 12 then
            inventoryCount = inventoryCount+1
            self:log(string.format("normal_ambient_plan object=%d locus=%d marker_set=%s noun=%s position=%s published=%s dead=%s",
                npc.object_id,npc.locus_id,npc.marker_set_name,npc.noun,point(npc.position),
                tostring(npc.is_published),tostring(npc.is_dead)))
        end
        if npc.locus_id == locusID then
            if npc.marker_set_name:lower() ~= markerSet:lower() then
                error("target locus belongs to an unexpected marker set; identity unsupported")
            end
            found = true
            self.seen[npc.object_id] = true
            self:log(string.format("requested_encounter_anchor object=%d locus=%d marker_set=%s noun=%s position=%s hp=%.3f published=%s dead=%s; encounter anchor is not per-member authored marker identity",
                npc.object_id,npc.locus_id,npc.marker_set_name,npc.noun,point(npc.position),npc.hit_point,
                tostring(npc.is_published),tostring(npc.is_dead)))
        end
        if distance(npc.position,badAnchor) <= 0.001 and math.abs(npc.position.z-badAnchor.z) <= 0.001 then
            self.candidates[npc.object_id] = true
            self:log(string.format("reported_point_candidate object=%d noun=%s actual_server_position=%s encounter_locus=%d encounter_marker_set=%s hp=%.3f published=%s dead=%s; point match is NOT authored-marker proof; raw birth mapping and source cluster join required",
                npc.object_id,npc.noun,point(npc.position),npc.locus_id,npc.marker_set_name,npc.hit_point,
                tostring(npc.is_published),tostring(npc.is_dead)))
        end
    end
    if not self.has_logged_inventory then
        self.has_logged_inventory = true
        self:log("bounded_normal_ambient_inventory_count=" .. tostring(inventoryCount)
            .. "; exact fullraw baseline contains the independent wider population")
    end
    self:log("requested_encounter_anchor_in_bounded_list=" .. tostring(found)
        .. "; absence is not a per-member placement or admission verdict; exact fullraw source join required")
    return found
end
function Trial:capture(label)
    self:read()
    local capture = must(self.client.Diagnostics:Capture("nocturna-" .. label))
    if capture.snapshot == nil or not capture.snapshot.is_complete then error("strict fullraw ambient capture unavailable") end
    self:log("capture=" .. label .. " request=" .. capture.snapshot.request .. " state_at="
        .. capture.snapshot.state_captured_at .. " manifest=" .. capture.manifest_path)
end
function Trial:observe(duration)
    local deadline = scenario.Time()+duration
    repeat
        local world = self:read()
        self:scan(world)
        check(scenario.Sleep(300))
    until scenario.Time() >= deadline
end
function Trial:stage()
    self.phase = "destination-local-fixture"
    local path = must(self.client.World:Path(nativeAnchor,nativeAnchor))
    self:log("native_anchor=" .. point(nativeAnchor) .. " local_projection_available=" .. tostring(path.is_available)
        .. " complete=" .. tostring(path.is_complete) .. " reason=" .. tostring(path.unavailable_reason))
    if not path.is_available or not path.is_complete or path.goal == nil
        or distance(path.goal.position,nativeAnchor) > 0.75 then
        self:log("INCONCLUSIVE destination-local mesh unavailable; no hero placement or recipe forcing")
        self:capture("local-projection-unavailable")
        return false
    end
    self:capture("before-fixture-placement")
    self:log("ONE hero fixture placement cross_component=true goal=" .. point(path.goal.position)
        .. "; setup only, no NPC teleport/correction, no entry-to-anchor walkability claim")
    must(self.client.World:PlaceHero(path.goal.position))
    local deadline = scenario.Time()+7000
    local arrived = false
    repeat
        local world,native = self:read()
        self:scan(world)
        if world.hero.is_movement_available and world.hero.movement_position ~= nil
            and distance(native.position,nativeAnchor) <= 0.75
            and distance(world.hero.movement_position,nativeAnchor) <= 0.75 then
            arrived = true
            self:log("independent_native_xy_arrival=true actual_native_z=" .. tostring(native.position.z)
                .. " planning_mesh_z=" .. tostring(world.hero.movement_position.z))
            break
        end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    self:capture("after-fixture-placement")
    if not arrived then error("hero fixture failed independent native/server XY arrival; no second placement") end
    return true
end
function Trial:walk()
    self.phase = "ordinary-ambient-trigger-walk"
    local world,native = self:read()
    if not world.hero.is_movement_available or world.hero.movement_position == nil
        or distance(world.hero.movement_position,native.position) > 0.75 then
        self:log("INCONCLUSIVE walk start lacks fresh native/server mesh XY agreement")
        return false
    end
    local start,goal = world.hero.movement_position,nil
    for _,offset in ipairs({{x=-4,y=4},{x=4,y=0},{x=0,y=4},{x=-4,y=0},{x=0,y=-4}}) do
        local requested = {x=start.x+offset.x,y=start.y+offset.y,z=start.z}
        local path = must(self.client.World:Path(start,requested))
        self:log("walk_candidate=" .. point(requested) .. " complete=" .. tostring(path.is_complete)
            .. " available=" .. tostring(path.is_available) .. " reason=" .. tostring(path.unavailable_reason))
        if path.is_available and path.is_complete and path.goal and distance(start,path.goal.position) >= 2
            and distance(start,path.goal.position) <= 7 then
            local projection = must(self.client.World:Project(path.goal.position)).projection
            if projection and projection.is_available and projection.is_on_screen then goal=path.goal.position; break end
        end
    end
    if goal == nil then self:log("INCONCLUSIVE no bounded connected on-screen normal walk; no forced population admission"); return false end
    local input = must(self.client.World:Click(goal))
    if not input.is_processed or not input.gameplay_click or not input.gameplay_click.is_press_poll_observed
        or not input.gameplay_click.is_release_poll_observed then error("native ordinary movement input incomplete; no replay") end
    local arrived,deadline = false,scenario.Time()+12000
    repeat
        world,native = self:read()
        self:scan(world)
        if distance(native.position,goal) <= 0.75 then arrived=true; break end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    self:log("ordinary_walk_goal=" .. point(goal) .. " native_xy_arrived=" .. tostring(arrived)
        .. " actual_native=" .. point(native.position) .. "; server receipt is not movement proof")
    self:capture("ordinary-walk-after")
    if not arrived then error("native ordinary walk arrival unavailable; no replay") end
    return true
end
function Trial:run()
    local catalog = must(self.client.World:NPCCatalog())
    local mission = must(self.client.Mission:SnapshotMission()).state
    if catalog.level:lower() ~= "nocturna_2" or mission.is_replay or mission.is_replay_randomized then
        error("expected fresh nonreplay Nocturna2 mission18 unavailable")
    end
    self:log("client_build=103 seed_hex=f722b0c4059d9bd4 ambient_suppressed=false mission=18 nonreplay=true actual_difficulty="
        .. tostring(catalog.difficulty) .. "; original48/53 threat and layout not asserted")
    self:capture("world-ready-before-fixture")
    local world = self:read()
    local found = self:scan(world)
    must(self.client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    if not found and not self:stage() then return end
    self:walk()
    self.phase = "normal-population-observation"
    self:observe(8000)
    self:capture("final-ambient")
    self:log("COLLECTION_COMPLETE requested_encounter_anchor_seen=" .. tostring(next(self.seen) ~= nil)
        .. " reported_point_candidate_seen=" .. tostring(next(self.candidates) ~= nil)
        .. " outcome=native_raw_analysis_pending; cluster anchor absence does not establish missing admission; raw birth/native mover and per-member source join must settle placement")
    self:log("reported_bad_anchor=" .. point(badAnchor) .. "; no NPC spawn/control or compensation applied")
end
return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-nocturna",hero_nouns={1667741389,3618328019,749013658},chain_progression=17}))
    local client = must(profile:Launch({client_id="drift-nocturna",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    local configuration = must(client.World:Configure({run_seed_hex="f722b0c4059d9bd4",is_ambient_population_suppressed=false}))
    if configuration.run_seed_hex ~= "0xf722b0c4059d9bd4" or configuration.is_ambient_population_suppressed ~= false
        or configuration.client_id ~= "drift-nocturna" or configuration.instance_id ~= client.InstanceID
        or configuration.pid ~= client.PID or configuration.user_id == nil or configuration.user_id <= 0
        or configuration.source ~= "server_focused_recipe" then
        error("exact full-width seed, ambient policy or owned configuration identity unavailable")
    end
    check(scenario.Log("NOCTURNA_DRIFT analytical_variant original_run_seed_hex=0xf722b0c405bf9bd4 original_chain_index=48 adjusted_run_seed_hex=0xf722b0c4059d9bd4 actual_chain_index=18 expected_map_seed_hex=0xb7c0d781; original XOR ((48 XOR 18) << 16), identical map derivation input only, NOT same threat/population/gameplay RNG; no recipe forcing"))
    check(scenario.Log(string.format("NOCTURNA_DRIFT configuration client=%s instance=%s pid=%d user=%d source=%s run_seed_hex=%s is_ambient_population_suppressed=%s; no numeric seed roundtrip",
        configuration.client_id,configuration.instance_id,configuration.pid,configuration.user_id,configuration.source,
        configuration.run_seed_hex,tostring(configuration.is_ambient_population_suppressed))))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(18))
    local world = must(client.World:Ready())
    local receipt = must(client.World:SnapshotNative())
    local native = receipt.gameplay_state
    if not receipt.is_processed or native == nil or not native.is_available or not native.is_world_active
        or not native.is_rig_ready or native.position == nil or native.controlled_handle == nil then error("native reserve hero unavailable") end
    local trial = setmetatable({client=client,phase="initial",seen={},candidates={},frame=native.frame_sequence,frame_at=scenario.Time(),pin={
        pid=client.PID,instance_id=client.InstanceID,user_id=world.user_id,game_id=world.game_id,
        peer_generation=world.peer_generation,transport_generation=world.transport_generation,zone_generation=world.zone_generation,
        hero_id=world.hero.object_id,hero_noun=world.hero.noun,handle=native.controlled_handle}},Trial)
    local isComplete,failure = pcall(Trial.run,trial)
    if not isComplete then
        local capture,captureError = client.Diagnostics:Capture("nocturna-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end
