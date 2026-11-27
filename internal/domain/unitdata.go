package domain

// Static LotV unit data (Liquipedia values, current patch). Costs are the
// total resources sunk into the unit as it stands, including what it morphed
// from (Baneling 50/25, Lair 450/100, OrbitalCommand 550/0, Archon 100/300),
// so army/loss values can be summed directly. Supply is the unit's total
// supply. BuildSeconds is the in-game time (Faster) of the last production
// step: train/build time, or morph time for morphs.

func u(name string, race Race, cat Category, minerals, gas int, supply, seconds float64, producedBy ...string) UnitInfo {
	return UnitInfo{Name: name, Race: race, Category: cat, Minerals: minerals, Gas: gas,
		Supply: supply, BuildSeconds: seconds, ProducedBy: producedBy}
}

// ign is a zero-cost ignored unit (spawns, eggs, cocoons, beacons, ...).
func ign(name string, race Race) UnitInfo {
	return UnitInfo{Name: name, Race: race, Category: CategoryIgnored}
}

var unitTable = indexUnits(
	// --- Protoss ---
	u("Probe", RaceProtoss, CategoryWorker, 50, 0, 1, 12, "Nexus"),
	u("Zealot", RaceProtoss, CategoryArmy, 100, 0, 2, 27, "Gateway", "WarpGate"),
	u("Sentry", RaceProtoss, CategoryArmy, 50, 100, 2, 26, "Gateway", "WarpGate"),
	u("Stalker", RaceProtoss, CategoryArmy, 125, 50, 2, 30, "Gateway", "WarpGate"),
	u("Adept", RaceProtoss, CategoryArmy, 100, 25, 2, 30, "Gateway", "WarpGate"),
	u("HighTemplar", RaceProtoss, CategoryArmy, 50, 150, 2, 39, "Gateway", "WarpGate"),
	u("DarkTemplar", RaceProtoss, CategoryArmy, 125, 125, 2, 39, "Gateway", "WarpGate"),
	u("Archon", RaceProtoss, CategoryArmy, 100, 300, 4, 9, "HighTemplar", "DarkTemplar"),
	u("Observer", RaceProtoss, CategoryArmy, 25, 75, 1, 21, "RoboticsFacility"),
	u("WarpPrism", RaceProtoss, CategoryArmy, 250, 0, 2, 36, "RoboticsFacility"),
	u("Immortal", RaceProtoss, CategoryArmy, 275, 100, 4, 39, "RoboticsFacility"),
	u("Colossus", RaceProtoss, CategoryArmy, 300, 200, 6, 54, "RoboticsFacility"),
	u("Disruptor", RaceProtoss, CategoryArmy, 150, 150, 3, 36, "RoboticsFacility"),
	u("Phoenix", RaceProtoss, CategoryArmy, 150, 100, 2, 25, "Stargate"),
	u("VoidRay", RaceProtoss, CategoryArmy, 250, 150, 4, 37, "Stargate"),
	u("Oracle", RaceProtoss, CategoryArmy, 150, 150, 3, 37, "Stargate"),
	u("Tempest", RaceProtoss, CategoryArmy, 250, 175, 5, 43, "Stargate"),
	u("Carrier", RaceProtoss, CategoryArmy, 350, 250, 6, 64, "Stargate"),
	u("Mothership", RaceProtoss, CategoryArmy, 400, 400, 8, 79, "Nexus"),

	u("Nexus", RaceProtoss, CategoryTownhall, 400, 0, 0, 71, "Probe"),
	u("Pylon", RaceProtoss, CategorySupply, 100, 0, 0, 18, "Probe"),
	u("Assimilator", RaceProtoss, CategoryStructure, 75, 0, 0, 21, "Probe"),
	u("Gateway", RaceProtoss, CategoryProduction, 150, 0, 0, 46, "Probe"),
	u("WarpGate", RaceProtoss, CategoryProduction, 150, 0, 0, 7, "Gateway"),
	u("Forge", RaceProtoss, CategoryTech, 150, 0, 0, 32, "Probe"),
	u("CyberneticsCore", RaceProtoss, CategoryTech, 150, 0, 0, 36, "Probe"),
	u("PhotonCannon", RaceProtoss, CategoryStructure, 150, 0, 0, 29, "Probe"),
	u("ShieldBattery", RaceProtoss, CategoryStructure, 100, 0, 0, 29, "Probe"),
	u("TwilightCouncil", RaceProtoss, CategoryTech, 150, 100, 0, 36, "Probe"),
	u("Stargate", RaceProtoss, CategoryProduction, 150, 150, 0, 43, "Probe"),
	u("RoboticsFacility", RaceProtoss, CategoryProduction, 150, 100, 0, 46, "Probe"),
	u("RoboticsBay", RaceProtoss, CategoryTech, 150, 150, 0, 46, "Probe"),
	u("TemplarArchive", RaceProtoss, CategoryTech, 150, 200, 0, 36, "Probe"),
	u("DarkShrine", RaceProtoss, CategoryTech, 150, 150, 0, 71, "Probe"),
	u("FleetBeacon", RaceProtoss, CategoryTech, 300, 200, 0, 43, "Probe"),

	ign("Interceptor", RaceProtoss),
	ign("AdeptPhaseShift", RaceProtoss),
	ign("DisruptorPhased", RaceProtoss),
	ign("OracleStasisTrap", RaceProtoss),

	// --- Terran ---
	u("SCV", RaceTerran, CategoryWorker, 50, 0, 1, 12, "CommandCenter", "OrbitalCommand", "PlanetaryFortress"),
	u("Marine", RaceTerran, CategoryArmy, 50, 0, 1, 18, "Barracks"),
	u("Marauder", RaceTerran, CategoryArmy, 100, 25, 2, 21, "Barracks"),
	u("Reaper", RaceTerran, CategoryArmy, 50, 50, 1, 32, "Barracks"),
	u("Ghost", RaceTerran, CategoryArmy, 150, 125, 2, 29, "Barracks"),
	u("Hellion", RaceTerran, CategoryArmy, 100, 0, 2, 21, "Factory"),
	u("HellionTank", RaceTerran, CategoryArmy, 100, 0, 2, 21, "Factory"),
	u("WidowMine", RaceTerran, CategoryArmy, 75, 25, 2, 21, "Factory"),
	u("SiegeTank", RaceTerran, CategoryArmy, 150, 125, 3, 32, "Factory"),
	u("Cyclone", RaceTerran, CategoryArmy, 125, 50, 3, 32, "Factory"),
	u("Thor", RaceTerran, CategoryArmy, 300, 200, 6, 43, "Factory"),
	u("VikingFighter", RaceTerran, CategoryArmy, 150, 75, 2, 30, "Starport"),
	u("Medivac", RaceTerran, CategoryArmy, 100, 100, 2, 30, "Starport"),
	u("Liberator", RaceTerran, CategoryArmy, 150, 125, 3, 43, "Starport"),
	u("Raven", RaceTerran, CategoryArmy, 100, 150, 2, 34, "Starport"),
	u("Banshee", RaceTerran, CategoryArmy, 150, 100, 3, 43, "Starport"),
	u("Battlecruiser", RaceTerran, CategoryArmy, 400, 300, 6, 64, "Starport"),

	u("CommandCenter", RaceTerran, CategoryTownhall, 400, 0, 0, 71, "SCV"),
	u("OrbitalCommand", RaceTerran, CategoryTownhall, 550, 0, 0, 25, "CommandCenter"),
	u("PlanetaryFortress", RaceTerran, CategoryTownhall, 550, 150, 0, 36, "CommandCenter"),
	u("SupplyDepot", RaceTerran, CategorySupply, 100, 0, 0, 21, "SCV"),
	u("Refinery", RaceTerran, CategoryStructure, 75, 0, 0, 21, "SCV"),
	u("Barracks", RaceTerran, CategoryProduction, 150, 0, 0, 46, "SCV"),
	u("Factory", RaceTerran, CategoryProduction, 150, 100, 0, 43, "SCV"),
	u("Starport", RaceTerran, CategoryProduction, 150, 100, 0, 36, "SCV"),
	u("EngineeringBay", RaceTerran, CategoryTech, 125, 0, 0, 25, "SCV"),
	u("Bunker", RaceTerran, CategoryStructure, 100, 0, 0, 29, "SCV"),
	u("MissileTurret", RaceTerran, CategoryStructure, 100, 0, 0, 18, "SCV"),
	u("SensorTower", RaceTerran, CategoryStructure, 125, 50, 0, 18, "SCV"),
	u("GhostAcademy", RaceTerran, CategoryTech, 150, 50, 0, 29, "SCV"),
	u("Armory", RaceTerran, CategoryTech, 150, 50, 0, 46, "SCV"),
	u("FusionCore", RaceTerran, CategoryTech, 150, 150, 0, 46, "SCV"),
	u("BarracksTechLab", RaceTerran, CategoryTech, 50, 25, 0, 18, "Barracks"),
	u("FactoryTechLab", RaceTerran, CategoryTech, 50, 25, 0, 18, "Factory"),
	u("StarportTechLab", RaceTerran, CategoryTech, 50, 25, 0, 18, "Starport"),
	u("TechLab", RaceTerran, CategoryTech, 50, 25, 0, 18, "Barracks", "Factory", "Starport"),
	u("BarracksReactor", RaceTerran, CategoryProduction, 50, 50, 0, 36, "Barracks"),
	u("FactoryReactor", RaceTerran, CategoryProduction, 50, 50, 0, 36, "Factory"),
	u("StarportReactor", RaceTerran, CategoryProduction, 50, 50, 0, 36, "Starport"),
	u("Reactor", RaceTerran, CategoryProduction, 50, 50, 0, 36, "Barracks", "Factory", "Starport"),

	// MULE is excluded from worker/army counts; signals match it by name.
	ign("MULE", RaceTerran),
	ign("AutoTurret", RaceTerran),
	ign("KD8Charge", RaceTerran),

	// --- Zerg ---
	u("Drone", RaceZerg, CategoryWorker, 50, 0, 1, 12, "Larva"),
	u("Overlord", RaceZerg, CategorySupply, 100, 0, 0, 18, "Larva"),
	u("Overseer", RaceZerg, CategoryArmy, 150, 50, 0, 12, "Overlord"),
	u("Zergling", RaceZerg, CategoryArmy, 25, 0, 0.5, 17, "Larva"),
	u("Queen", RaceZerg, CategoryArmy, 150, 0, 2, 36, "Hatchery", "Lair", "Hive"),
	u("Roach", RaceZerg, CategoryArmy, 75, 25, 2, 19, "Larva"),
	u("Ravager", RaceZerg, CategoryArmy, 100, 100, 3, 9, "Roach"),
	u("Baneling", RaceZerg, CategoryArmy, 50, 25, 0.5, 14, "Zergling"),
	u("Hydralisk", RaceZerg, CategoryArmy, 100, 50, 2, 24, "Larva"),
	u("LurkerMP", RaceZerg, CategoryArmy, 150, 150, 3, 18, "Hydralisk"),
	u("Infestor", RaceZerg, CategoryArmy, 100, 150, 2, 36, "Larva"),
	u("SwarmHostMP", RaceZerg, CategoryArmy, 100, 75, 3, 29, "Larva"),
	u("Ultralisk", RaceZerg, CategoryArmy, 275, 200, 6, 39, "Larva"),
	u("Mutalisk", RaceZerg, CategoryArmy, 100, 100, 2, 24, "Larva"),
	u("Corruptor", RaceZerg, CategoryArmy, 150, 100, 2, 29, "Larva"),
	u("BroodLord", RaceZerg, CategoryArmy, 300, 250, 4, 24, "Corruptor"),
	u("Viper", RaceZerg, CategoryArmy, 100, 200, 3, 29, "Larva"),

	u("Hatchery", RaceZerg, CategoryTownhall, 300, 0, 0, 71, "Drone"),
	u("Lair", RaceZerg, CategoryTownhall, 450, 100, 0, 57, "Hatchery"),
	u("Hive", RaceZerg, CategoryTownhall, 650, 250, 0, 71, "Lair"),
	u("Extractor", RaceZerg, CategoryStructure, 25, 0, 0, 21, "Drone"),
	u("SpawningPool", RaceZerg, CategoryTech, 200, 0, 0, 46, "Drone"),
	u("EvolutionChamber", RaceZerg, CategoryTech, 75, 0, 0, 25, "Drone"),
	u("RoachWarren", RaceZerg, CategoryTech, 150, 0, 0, 39, "Drone"),
	u("BanelingNest", RaceZerg, CategoryTech, 100, 50, 0, 43, "Drone"),
	u("SpineCrawler", RaceZerg, CategoryStructure, 100, 0, 0, 36, "Drone"),
	u("SporeCrawler", RaceZerg, CategoryStructure, 75, 0, 0, 21, "Drone"),
	u("HydraliskDen", RaceZerg, CategoryTech, 100, 100, 0, 29, "Drone"),
	u("LurkerDenMP", RaceZerg, CategoryTech, 100, 150, 0, 57, "Drone"),
	u("InfestationPit", RaceZerg, CategoryTech, 100, 100, 0, 36, "Drone"),
	u("Spire", RaceZerg, CategoryTech, 200, 200, 0, 71, "Drone"),
	u("GreaterSpire", RaceZerg, CategoryTech, 300, 350, 0, 71, "Spire"),
	u("UltraliskCavern", RaceZerg, CategoryTech, 150, 200, 0, 46, "Drone"),
	u("NydusNetwork", RaceZerg, CategoryStructure, 150, 150, 0, 36, "Drone"),
	u("NydusCanal", RaceZerg, CategoryStructure, 75, 75, 0, 14, "NydusNetwork"),

	ign("Larva", RaceZerg),
	ign("Egg", RaceZerg),
	ign("Broodling", RaceZerg),
	ign("BroodlingEscort", RaceZerg),
	ign("LocustMP", RaceZerg),
	ign("LocustMPFlying", RaceZerg),
	ign("CreepTumor", RaceZerg),
	ign("CreepTumorBurrowed", RaceZerg),
	ign("CreepTumorQueen", RaceZerg),
	ign("Changeling", RaceZerg),
	ign("ChangelingZealot", RaceZerg),
	ign("ChangelingMarine", RaceZerg),
	ign("ChangelingMarineShield", RaceZerg),
	ign("ChangelingZergling", RaceZerg),
	ign("ChangelingZerglingWings", RaceZerg),
	// Morph cocoons: the unit is in transit between two types.
	ign("BanelingCocoon", RaceZerg),
	ign("RavagerCocoon", RaceZerg),
	ign("LurkerMPEgg", RaceZerg),
	ign("BroodLordCocoon", RaceZerg),
	ign("OverlordCocoon", RaceZerg),
	ign("TransportOverlordCocoon", RaceZerg),

	// --- Race-neutral player-owned markers ---
	ign("BeaconArmy", ""),
	ign("BeaconAttack", ""),
	ign("BeaconAuto", ""),
	ign("BeaconClaim", ""),
	ign("BeaconCustom1", ""),
	ign("BeaconCustom2", ""),
	ign("BeaconCustom3", ""),
	ign("BeaconCustom4", ""),
	ign("BeaconDefend", ""),
	ign("BeaconDetect", ""),
	ign("BeaconExpand", ""),
	ign("BeaconHarass", ""),
	ign("BeaconIdle", ""),
	ign("BeaconRally", ""),
	ign("BeaconScout", ""),
	ign("InvisibleTargetDummy", ""),
)

// unitAliases maps mode variants (sieged, burrowed, flying, lowered, ...)
// to the base unit whose info they share.
var unitAliases = map[string]string{
	"SiegeTankSieged":      "SiegeTank",
	"WidowMineBurrowed":    "WidowMine",
	"VikingAssault":        "VikingFighter",
	"LiberatorAG":          "Liberator",
	"ThorAP":               "Thor",
	"CycloneLockOn":        "Cyclone",
	"HellionTankBurrowed":  "HellionTank",
	"SupplyDepotLowered":   "SupplyDepot",
	"BarracksFlying":       "Barracks",
	"FactoryFlying":        "Factory",
	"StarportFlying":       "Starport",
	"CommandCenterFlying":  "CommandCenter",
	"OrbitalCommandFlying": "OrbitalCommand",
	"WarpPrismPhasing":     "WarpPrism",
	"ObserverSiegeMode":    "Observer",
	"OverseerSiegeMode":    "Overseer",
	"OverlordTransport":    "Overlord",
	"DroneBurrowed":        "Drone",
	"ZerglingBurrowed":     "Zergling",
	"BanelingBurrowed":     "Baneling",
	"RoachBurrowed":        "Roach",
	"RavagerBurrowed":      "Ravager",
	"HydraliskBurrowed":    "Hydralisk",
	"LurkerMPBurrowed":     "LurkerMP",
	"InfestorBurrowed":     "Infestor",
	"SwarmHostBurrowedMP":  "SwarmHostMP",
	"UltraliskBurrowed":    "Ultralisk",
	"QueenBurrowed":        "Queen",
	"SpineCrawlerUprooted": "SpineCrawler",
	"SporeCrawlerUprooted": "SporeCrawler",
	"AssimilatorRich":      "Assimilator",
	"RefineryRich":         "Refinery",
	"ExtractorRich":        "Extractor",
}

func indexUnits(us ...UnitInfo) map[string]UnitInfo {
	m := make(map[string]UnitInfo, len(us))
	for _, x := range us {
		m[x.Name] = x
	}
	return m
}

// upgradeSeconds holds research times (in-game seconds, Faster) keyed by
// the tracker's upgrade name.
var upgradeSeconds = map[string]float64{
	// Protoss
	"WarpGateResearch":           100,
	"BlinkTech":                  121,
	"Charge":                     100,
	"AdeptPiercingAttack":        100,
	"PsiStormTech":               79,
	"DarkTemplarBlinkUpgrade":    121,
	"ObserverGraviticBooster":    57,
	"GraviticDrive":              57,
	"ExtendedThermalLance":       100,
	"PhoenixRangeUpgrade":        64,
	"VoidRaySpeedUpgrade":        57,
	"TempestGroundAttackUpgrade": 100,
	"ProtossGroundWeaponsLevel1": 129, "ProtossGroundWeaponsLevel2": 154, "ProtossGroundWeaponsLevel3": 179,
	"ProtossGroundArmorsLevel1": 129, "ProtossGroundArmorsLevel2": 154, "ProtossGroundArmorsLevel3": 179,
	"ProtossShieldsLevel1": 129, "ProtossShieldsLevel2": 154, "ProtossShieldsLevel3": 179,
	"ProtossAirWeaponsLevel1": 129, "ProtossAirWeaponsLevel2": 154, "ProtossAirWeaponsLevel3": 179,
	"ProtossAirArmorsLevel1": 129, "ProtossAirArmorsLevel2": 154, "ProtossAirArmorsLevel3": 179,

	// Terran
	"Stimpack":                           100,
	"ShieldWall":                         79,
	"PunisherGrenades":                   43,
	"PersonalCloaking":                   86,
	"HighCapacityBarrels":                79,
	"DrillClaws":                         79,
	"SmartServos":                        79,
	"BansheeCloak":                       79,
	"BansheeSpeed":                       79,
	"InterferenceMatrix":                 57,
	"LiberatorAGRangeUpgrade":            79,
	"BattlecruiserEnableSpecializations": 100,
	"HiSecAutoTracking":                  57,
	// Unverified (not in the reference corpus; best recollection of the
	// current patch): Cyclone lock-on damage upgrade.
	"CycloneLockOnDamageUpgrade":  100,
	"TerranBuildingArmor":         100,
	"TerranInfantryWeaponsLevel1": 114, "TerranInfantryWeaponsLevel2": 136, "TerranInfantryWeaponsLevel3": 157,
	"TerranInfantryArmorsLevel1": 114, "TerranInfantryArmorsLevel2": 136, "TerranInfantryArmorsLevel3": 157,
	"TerranVehicleWeaponsLevel1": 114, "TerranVehicleWeaponsLevel2": 136, "TerranVehicleWeaponsLevel3": 157,
	"TerranShipWeaponsLevel1": 114, "TerranShipWeaponsLevel2": 136, "TerranShipWeaponsLevel3": 157,
	"TerranVehicleAndShipArmorsLevel1": 114, "TerranVehicleAndShipArmorsLevel2": 136, "TerranVehicleAndShipArmorsLevel3": 157,

	// Zerg
	"zerglingmovementspeed":  79,
	"zerglingattackspeed":    93,
	"overlordspeed":          43,
	"Burrow":                 71,
	"CentrificalHooks":       71,
	"GlialReconstitution":    79,
	"TunnelingClaws":         79,
	"EvolveGroovedSpines":    50,
	"EvolveMuscularAugments": 71,
	"ChitinousPlating":       79,
	"AnabolicSynthesis":      43,
	"DiggingClaws":           57,
	"LurkerRange":            57,
	// Unverified (not in the reference corpus; best recollection of the
	// current patch): Hydralisk Frenzy.
	"Frenzy":                 71,
	"ZergMeleeWeaponsLevel1": 114, "ZergMeleeWeaponsLevel2": 136, "ZergMeleeWeaponsLevel3": 157,
	"ZergMissileWeaponsLevel1": 114, "ZergMissileWeaponsLevel2": 136, "ZergMissileWeaponsLevel3": 157,
	"ZergGroundArmorsLevel1": 114, "ZergGroundArmorsLevel2": 136, "ZergGroundArmorsLevel3": 157,
	"ZergFlyerWeaponsLevel1": 114, "ZergFlyerWeaponsLevel2": 136, "ZergFlyerWeaponsLevel3": 157,
	"ZergFlyerArmorsLevel1": 114, "ZergFlyerArmorsLevel2": 136, "ZergFlyerArmorsLevel3": 157,
}
