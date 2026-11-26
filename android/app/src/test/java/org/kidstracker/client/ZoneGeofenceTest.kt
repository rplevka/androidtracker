package org.kidstracker.client

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.abs

class ZoneGeofenceTest {
    private fun square(
        edge: Double = 1.0,
        hysteresisM: Double = 25.0,
        dwellSeconds: Int = 0,
        allowedArea: Boolean = false,
    ) = TrackerZone(
        id = "school",
        name = "School",
        priority = 0,
        polygons = listOf(
            ZonePolygon(
                outer = listOf(
                    GeoPoint(0.0, 0.0),
                    GeoPoint(0.0, edge),
                    GeoPoint(edge, edge),
                    GeoPoint(edge, 0.0),
                ),
                holes = emptyList(),
            )
        ),
        allowedArea = allowedArea,
        hysteresisM = hysteresisM,
        dwellSeconds = dwellSeconds,
    )

    private fun zoneState(state: String) = ZoneState(state)

    @Test
    fun pointInPolygonAndHole() {
        val outer = square()
        assertTrue(ZoneGeofence.contains(outer, 0.5, 0.5))
        assertFalse(ZoneGeofence.contains(outer, 2.0, 2.0))

        val withHole = square().copy(
            polygons = listOf(
                ZonePolygon(
                    outer = listOf(
                        GeoPoint(0.0, 0.0),
                        GeoPoint(0.0, 1.0),
                        GeoPoint(1.0, 1.0),
                        GeoPoint(1.0, 0.0),
                    ),
                    holes = listOf(
                        listOf(
                            GeoPoint(0.4, 0.4),
                            GeoPoint(0.4, 0.6),
                            GeoPoint(0.6, 0.6),
                            GeoPoint(0.6, 0.4),
                        )
                    ),
                )
            )
        )
        assertFalse(ZoneGeofence.contains(withHole, 0.5, 0.5))
        assertTrue(ZoneGeofence.contains(withHole, 0.2, 0.2))
    }

    @Test
    fun boundaryDistanceIsMeasuredFromTheNearestEdge() {
        val zone = square(edge = 0.01, hysteresisM = 0.0)
        val distance = ZoneGeofence.boundaryDistanceMeters(zone, 0.005, 0.001)
        assertTrue("distance=$distance", abs(distance - 111.3) < 20.0)
    }

    @Test
    fun hysteresisKeepsThePreviousStateWhenThePointIsNearTheBoundary() {
        val zone = square(edge = 0.01, hysteresisM = 25.0)
        val previous = mapOf("school" to zoneState(ZoneGeofence.STATE_INSIDE))
        val evaluation = ZoneGeofence.evaluate(
            zones = listOf(zone),
            previousStates = previous,
            previousPoint = GeoPoint(0.005, 0.005),
            currentPoint = GeoPoint(0.005, -0.00009),
            accuracyM = 5f,
            nowMillis = 1_000L,
        )
        assertEquals(ZoneGeofence.STATE_INSIDE, evaluation.states["school"]?.state)
        assertTrue(evaluation.transitions.isEmpty())
    }

    @Test
    fun dwellDelaysAConfirmedTransition() {
        val zone = square(edge = 0.01, hysteresisM = 25.0, dwellSeconds = 60)
        val previous = mapOf("school" to zoneState(ZoneGeofence.STATE_INSIDE))
        val point = GeoPoint(0.005, -0.00045)

        val first = ZoneGeofence.evaluate(
            zones = listOf(zone),
            previousStates = previous,
            previousPoint = GeoPoint(0.005, 0.005),
            currentPoint = point,
            accuracyM = 5f,
            nowMillis = 1_000L,
        )
        assertEquals(ZoneGeofence.STATE_INSIDE, first.states["school"]?.state)
        assertTrue(first.transitions.isEmpty())
        assertEquals(ZoneGeofence.STATE_OUTSIDE, first.states["school"]?.candidate)

        val beforeDwell = ZoneGeofence.evaluate(
            zones = listOf(zone),
            previousStates = first.states,
            previousPoint = point,
            currentPoint = point,
            accuracyM = 5f,
            nowMillis = 31_000L,
        )
        assertEquals(ZoneGeofence.STATE_INSIDE, beforeDwell.states["school"]?.state)
        assertTrue(beforeDwell.transitions.isEmpty())

        val afterDwell = ZoneGeofence.evaluate(
            zones = listOf(zone),
            previousStates = beforeDwell.states,
            previousPoint = point,
            currentPoint = point,
            accuracyM = 5f,
            nowMillis = 62_000L,
        )
        assertEquals(ZoneGeofence.STATE_OUTSIDE, afterDwell.states["school"]?.state)
        assertEquals(1, afterDwell.transitions.size)
        assertEquals(ZoneGeofence.EVENT_EXIT, afterDwell.transitions[0].event)
    }

    @Test
    fun firstEvaluationSeedsWithoutAnEvent() {
        val zone = square(edge = 1.0, hysteresisM = 0.0, dwellSeconds = 0)
        val evaluation = ZoneGeofence.evaluate(
            zones = listOf(zone),
            previousStates = emptyMap(),
            previousPoint = null,
            currentPoint = GeoPoint(0.5, 0.5),
            accuracyM = 0f,
            nowMillis = 1_000L,
        )
        assertEquals(ZoneGeofence.STATE_INSIDE, evaluation.states["school"]?.state)
        assertTrue(evaluation.transitions.isEmpty())
    }

    @Test
    fun parsesAllowedAreaPolicyFields() {
        val json = JSONArray().put(
            JSONObject(
                """
                {"id":"school","name":"School","priority":20,"allowed_area":true,
                 "hysteresis_m":30,"dwell_seconds":5,"cooldown_seconds":240,
                 "steady_state":{"mode":"custom","location_interval_seconds":15,"sync_interval_seconds":45},
                 "on_enter":{"boost_enabled":true,"boost_seconds":600,"location_interval_seconds":10,"sync_interval_seconds":30},
                 "on_exit":{"boost_enabled":true,"boost_seconds":300,"location_interval_seconds":20,"sync_interval_seconds":40},
                 "geometry":{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[1,0],[0,0]]]}}
                """.trimIndent()
            )
        )
        val zone = ZoneGeofence.parseZones(json).single()
        assertTrue(zone.allowedArea)
        assertEquals(30.0, zone.hysteresisM, 0.001)
        assertEquals(5, zone.dwellSeconds)
        assertEquals(240, zone.cooldownSeconds)
        assertEquals("custom", zone.steadyState.mode)
        assertEquals(15, zone.steadyState.locationIntervalSeconds)
        assertEquals(45, zone.steadyState.syncIntervalSeconds)
        assertTrue(zone.onEnter.enabled)
        assertEquals(600, zone.onEnter.seconds)
        assertEquals(300, zone.onExit.seconds)
        assertEquals(20, zone.onExit.locationIntervalSeconds)
        assertEquals(40, zone.onExit.syncIntervalSeconds)
    }
}
