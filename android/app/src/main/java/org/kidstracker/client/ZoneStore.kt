package org.kidstracker.client

import android.content.Context
import android.location.Location
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min

data class GeoPoint(val latitude: Double, val longitude: Double)

data class ZonePolygon(
    val outer: List<GeoPoint>,
    val holes: List<List<GeoPoint>>,
)

data class ZoneSteadyState(
    val mode: String = "inherit",
    val locationIntervalSeconds: Int? = null,
    val syncIntervalSeconds: Int? = null,
)

data class ZoneBoost(
    val enabled: Boolean = false,
    val seconds: Int = 600,
    val locationIntervalSeconds: Int = 10,
    val syncIntervalSeconds: Int = 30,
)

data class TrackerZone(
    val id: String,
    val name: String,
    val priority: Int,
    val polygons: List<ZonePolygon>,
    val allowedArea: Boolean = false,
    val hysteresisM: Double = 25.0,
    val dwellSeconds: Int = 0,
    val steadyState: ZoneSteadyState = ZoneSteadyState(),
    val onEnter: ZoneBoost = ZoneBoost(),
    val onExit: ZoneBoost = ZoneBoost(),
    val cooldownSeconds: Int = 300,
)

data class ZoneState(
    val state: String,
    val candidate: String? = null,
    val candidateSince: Long? = null,
    val lastAccuracyM: Float = 0f,
)

data class ZoneTransition(val zone: TrackerZone, val event: String)

data class ZoneEvaluation(
    val states: Map<String, ZoneState>,
    val transitions: List<ZoneTransition>,
)

object ZoneGeofence {
    const val STATE_INSIDE = "inside"
    const val STATE_OUTSIDE = "outside"
    const val STATE_UNKNOWN = "unknown"
    const val EVENT_ENTER = "enter"
    const val EVENT_EXIT = "exit"

    fun parseZones(zonesJson: JSONArray): List<TrackerZone> {
        val zones = mutableListOf<TrackerZone>()
        for (index in 0 until zonesJson.length()) {
            val item = zonesJson.optJSONObject(index) ?: continue
            val id = item.optString("id").trim()
            if (id.isEmpty()) continue
            val geometry = item.optJSONObject("geometry") ?: continue
            val polygons = parseGeometry(geometry)
            if (polygons.isEmpty()) continue
            zones.add(
                TrackerZone(
                    id = id,
                    name = item.optString("name", id),
                    priority = item.optInt("priority", 0),
                    polygons = polygons,
                    allowedArea = item.optBoolean("allowed_area", false),
                    hysteresisM = item.optDouble("hysteresis_m", 25.0).coerceIn(0.0, 1000.0),
                    dwellSeconds = item.optInt("dwell_seconds", 0).coerceIn(0, 86400),
                    steadyState = parseSteadyState(item.optJSONObject("steady_state")),
                    onEnter = parseBoost(item.optJSONObject("on_enter")),
                    onExit = parseBoost(item.optJSONObject("on_exit")),
                    cooldownSeconds = item.optInt("cooldown_seconds", 300).coerceIn(0, 86400),
                )
            )
        }
        return zones.sortedByDescending { it.priority }
    }

    private fun parseSteadyState(json: JSONObject?): ZoneSteadyState {
        if (json == null) return ZoneSteadyState()
        val mode = json.optString("mode", "inherit").ifBlank { "inherit" }
        return ZoneSteadyState(
            mode = if (mode == "custom") "custom" else "inherit",
            locationIntervalSeconds = json.optInt("location_interval_seconds", 0).takeIf { it > 0 },
            syncIntervalSeconds = json.optInt("sync_interval_seconds", 0).takeIf { it > 0 },
        )
    }

    private fun parseBoost(json: JSONObject?): ZoneBoost {
        if (json == null) return ZoneBoost()
        return ZoneBoost(
            enabled = json.optBoolean("boost_enabled", false),
            seconds = json.optInt("boost_seconds", 600).coerceIn(1, 86400),
            locationIntervalSeconds = json.optInt("location_interval_seconds", 10).coerceIn(1, 86400),
            syncIntervalSeconds = json.optInt("sync_interval_seconds", 30).coerceIn(1, 86400),
        )
    }

    private fun parseGeometry(geometry: JSONObject): List<ZonePolygon> {
        val coordinates = geometry.optJSONArray("coordinates") ?: return emptyList()
        return when (geometry.optString("type")) {
            "Polygon" -> listOfNotNull(parsePolygon(coordinates))
            "MultiPolygon" -> (0 until coordinates.length()).mapNotNull { index ->
                coordinates.optJSONArray(index)?.let(::parsePolygon)
            }
            else -> emptyList()
        }
    }

    private fun parsePolygon(polygonCoordinates: JSONArray): ZonePolygon? {
        if (polygonCoordinates.length() == 0) return null
        val outer = parseRing(polygonCoordinates.optJSONArray(0)) ?: return null
        val holes = (1 until polygonCoordinates.length()).mapNotNull { index ->
            parseRing(polygonCoordinates.optJSONArray(index))
        }
        return ZonePolygon(outer, holes)
    }

    private fun parseRing(ringJson: JSONArray?): List<GeoPoint>? {
        if (ringJson == null || ringJson.length() < 3) return null
        val points = ArrayList<GeoPoint>(ringJson.length())
        for (index in 0 until ringJson.length()) {
            val pair = ringJson.optJSONArray(index) ?: continue
            if (pair.length() < 2) continue
            val longitude = pair.optDouble(0, Double.NaN)
            val latitude = pair.optDouble(1, Double.NaN)
            if (latitude.isFinite() && longitude.isFinite()) {
                points.add(GeoPoint(latitude, longitude))
            }
        }
        return if (points.size >= 3) points else null
    }

    fun contains(zone: TrackerZone, latitude: Double, longitude: Double): Boolean =
        zone.polygons.any { polygon ->
            pointInRing(latitude, longitude, polygon.outer) &&
                polygon.holes.none { hole -> pointInRing(latitude, longitude, hole) }
        }

    private fun pointInRing(latitude: Double, longitude: Double, ring: List<GeoPoint>): Boolean {
        if (ring.size < 3) return false
        var inside = false
        var previous = ring.last()
        for (current in ring) {
            val crossesLatitude = (current.latitude > latitude) != (previous.latitude > latitude)
            if (crossesLatitude) {
                val longitudeAtLatitude = (previous.longitude - current.longitude) *
                    (latitude - current.latitude) / (previous.latitude - current.latitude) +
                    current.longitude
                if (longitude < longitudeAtLatitude) inside = !inside
            }
            previous = current
        }
        return inside
    }

    /**
     * Minimum distance from the point to any outer or hole boundary, in meters.
     * A local equirectangular projection is accurate enough for the small
     * geofences this app uses and keeps the phone free of a geometry dependency.
     */
    fun boundaryDistanceMeters(zone: TrackerZone, latitude: Double, longitude: Double): Double {
        val metersPerDegreeLat = 111_320.0
        val metersPerDegreeLon = 111_320.0 * cos(Math.toRadians(latitude))
        var best = Double.MAX_VALUE
        for (polygon in zone.polygons) {
            val rings = ArrayList<List<GeoPoint>>(polygon.holes.size + 1)
            rings.add(polygon.outer)
            rings.addAll(polygon.holes)
            for (ring in rings) {
                if (ring.size < 2) continue
                for (index in ring.indices) {
                    val a = ring[index]
                    val b = ring[(index + 1) % ring.size]
                    val ax = (a.longitude - longitude) * metersPerDegreeLon
                    val ay = (a.latitude - latitude) * metersPerDegreeLat
                    val bx = (b.longitude - longitude) * metersPerDegreeLon
                    val by = (b.latitude - latitude) * metersPerDegreeLat
                    best = min(best, distanceToSegment(0.0, 0.0, ax, ay, bx, by))
                }
            }
        }
        return if (best == Double.MAX_VALUE) 0.0 else best
    }

    private fun distanceToSegment(
        px: Double,
        py: Double,
        ax: Double,
        ay: Double,
        bx: Double,
        by: Double,
    ): Double {
        val dx = bx - ax
        val dy = by - ay
        val lengthSquared = dx * dx + dy * dy
        if (lengthSquared == 0.0) return Math.hypot(px - ax, py - ay)
        val t = (((px - ax) * dx + (py - ay) * dy) / lengthSquared).coerceIn(0.0, 1.0)
        val closestX = ax + t * dx
        val closestY = ay + t * dy
        return Math.hypot(px - closestX, py - closestY)
    }

    @Suppress("UNUSED_PARAMETER")
    fun evaluate(
        zones: List<TrackerZone>,
        previousStates: Map<String, ZoneState>,
        previousPoint: GeoPoint?,
        currentPoint: GeoPoint,
        accuracyM: Float,
        nowMillis: Long,
    ): ZoneEvaluation {
        val states = LinkedHashMap<String, ZoneState>(zones.size)
        val transitions = mutableListOf<ZoneTransition>()
        for (zone in zones) {
            val inside = contains(zone, currentPoint.latitude, currentPoint.longitude)
            val boundaryM = boundaryDistanceMeters(zone, currentPoint.latitude, currentPoint.longitude)
            val buffer = max(zone.hysteresisM, min(accuracyM.toDouble().coerceAtLeast(0.0), 500.0))
            val candidate = when {
                inside && boundaryM >= buffer -> STATE_INSIDE
                !inside && boundaryM >= buffer -> STATE_OUTSIDE
                else -> null
            }
            val previous = previousStates[zone.id] ?: ZoneState(STATE_UNKNOWN)
            var state = previous.state
            var candidateState = previous.candidate
            var candidateSince = previous.candidateSince

            when {
                candidate == null -> Unit
                candidate == state -> {
                    candidateState = null
                    candidateSince = null
                }
                else -> {
                    if (candidateState != candidate || candidateSince == null) {
                        candidateState = candidate
                        candidateSince = nowMillis
                    }
                    val since = candidateSince ?: nowMillis
                    if (nowMillis - since >= zone.dwellSeconds.toLong() * 1000L) {
                        if (state != STATE_UNKNOWN && state != candidate) {
                            transitions.add(
                                ZoneTransition(
                                    zone,
                                    if (candidate == STATE_INSIDE) EVENT_ENTER else EVENT_EXIT,
                                )
                            )
                        }
                        state = candidate
                        candidateState = null
                        candidateSince = null
                    }
                }
            }

            states[zone.id] = ZoneState(
                state = state,
                candidate = candidateState,
                candidateSince = candidateSince,
                lastAccuracyM = accuracyM,
            )
        }
        return ZoneEvaluation(states, transitions)
    }
}

object ZoneStore {
    private const val PREF_ZONES_JSON = "zones_json"
    private const val PREF_ZONES_ETAG = "zones_etag"
    private const val PREF_ZONE_STATES = "zone_states"
    private const val PREF_ZONES_LOADED = "zones_loaded"

    private fun preferences(context: Context) =
        context.getSharedPreferences(TrackerService.PREFERENCES, Context.MODE_PRIVATE)

    fun cachedEtag(context: Context): String? =
        preferences(context).getString(PREF_ZONES_ETAG, null)

    fun isLoaded(context: Context): Boolean =
        preferences(context).getBoolean(PREF_ZONES_LOADED, false)

    fun markLoaded(context: Context) {
        preferences(context).edit().putBoolean(PREF_ZONES_LOADED, true).apply()
    }

    fun cachedZones(context: Context): List<TrackerZone> {
        return try {
            val raw = preferences(context).getString(PREF_ZONES_JSON, null)
            if (raw == null) {
                preferences(context).edit().putBoolean(PREF_ZONES_LOADED, false).apply()
                emptyList()
            } else {
                ZoneGeofence.parseZones(JSONArray(raw))
            }
        } catch (_: Exception) {
            preferences(context).edit().putBoolean(PREF_ZONES_LOADED, false).apply()
            emptyList()
        }
    }

    fun cachedStates(context: Context): Map<String, ZoneState> = try {
        parseStates(preferences(context).getString(PREF_ZONE_STATES, null))
    } catch (_: Exception) {
        emptyMap()
    }

    fun save(context: Context, etag: String?, zones: JSONArray) {
        val prefs = preferences(context)
        val previousEtag = prefs.getString(PREF_ZONES_ETAG, null)
        val editor = prefs.edit()
            .putString(PREF_ZONES_JSON, zones.toString())
            .putString(PREF_ZONES_ETAG, etag)
            .putBoolean(PREF_ZONES_LOADED, true)
        if (previousEtag != etag) editor.remove(PREF_ZONE_STATES)
        editor.apply()
    }

    fun updateEtag(context: Context, etag: String?) {
        preferences(context).edit()
            .putString(PREF_ZONES_ETAG, etag)
            .putBoolean(PREF_ZONES_LOADED, true)
            .apply()
    }

    fun evaluate(context: Context, location: Location): ZoneEvaluation = try {
        val zones = cachedZones(context)
        if (zones.isEmpty()) {
            ZoneEvaluation(emptyMap(), emptyList())
        } else {
            val prefs = preferences(context)
            val previousStates = parseStates(prefs.getString(PREF_ZONE_STATES, null))
            val previousLatitude = prefs.getFloat(TrackerService.PREF_LAST_LAT, Float.NaN)
            val previousLongitude = prefs.getFloat(TrackerService.PREF_LAST_LON, Float.NaN)
            val previousPoint = if (previousLatitude.isFinite() && previousLongitude.isFinite()) {
                GeoPoint(previousLatitude.toDouble(), previousLongitude.toDouble())
            } else {
                null
            }
            val result = ZoneGeofence.evaluate(
                zones = zones,
                previousStates = previousStates,
                previousPoint = previousPoint,
                currentPoint = GeoPoint(location.latitude, location.longitude),
                accuracyM = location.accuracy,
                nowMillis = if (location.time > 0) location.time else System.currentTimeMillis(),
            )
            saveStates(prefs, result.states)
            result
        }
    } catch (_: Exception) {
        // Zone evaluation is an optimization; never fail location tracking because
        // cached geometry or state is malformed.
        ZoneEvaluation(emptyMap(), emptyList())
    }

    private fun parseStates(raw: String?): Map<String, ZoneState> {
        if (raw.isNullOrBlank()) return emptyMap()
        val json = JSONObject(raw)
        val states = LinkedHashMap<String, ZoneState>(json.length())
        for (key in json.keys()) {
            when (val value = json.opt(key)) {
                is JSONObject -> {
                    val state = value.optString("state")
                    if (state == ZoneGeofence.STATE_INSIDE ||
                        state == ZoneGeofence.STATE_OUTSIDE ||
                        state == ZoneGeofence.STATE_UNKNOWN
                    ) {
                        states[key] = ZoneState(
                            state = state,
                            candidate = value.optString("candidate").takeIf { it.isNotEmpty() },
                            candidateSince = if (value.has("candidate_since")) {
                                value.optLong("candidate_since")
                            } else {
                                null
                            },
                            lastAccuracyM = value.optDouble("last_accuracy_m", 0.0).toFloat(),
                        )
                    }
                }
                is String -> {
                    if (value == ZoneGeofence.STATE_INSIDE ||
                        value == ZoneGeofence.STATE_OUTSIDE ||
                        value == ZoneGeofence.STATE_UNKNOWN
                    ) {
                        states[key] = ZoneState(value)
                    }
                }
            }
        }
        return states
    }

    private fun saveStates(
        preferences: android.content.SharedPreferences,
        states: Map<String, ZoneState>,
    ) {
        val json = JSONObject()
        for ((zoneId, state) in states) {
            val item = JSONObject()
                .put("state", state.state)
                .put("last_accuracy_m", state.lastAccuracyM.toDouble())
            state.candidate?.let { item.put("candidate", it) }
            state.candidateSince?.let { item.put("candidate_since", it) }
            json.put(zoneId, item)
        }
        preferences.edit().putString(PREF_ZONE_STATES, json.toString()).apply()
    }
}
