import { Link, Navigate, Route, Routes } from 'react-router-dom'
import { AuthProvider, useAuth } from './auth.jsx'
import { FeatureDisabled, FeaturesProvider, useFeatures } from './features.jsx'
import { routeFeatures, SIDE_MENU_DESTINATIONS } from './sideMenu.js'
import Login from './pages/Login.jsx'
import Conformance from './pages/Conformance.jsx'
import DashboardLayout from './pages/dashboard/DashboardLayout.jsx'
import Overview from './pages/dashboard/Overview.jsx'
import Resources from './pages/dashboard/Resources.jsx'
import Topology from './pages/dashboard/Topology.jsx'
import Services from './pages/dashboard/Services.jsx'
import Requests from './pages/dashboard/Requests.jsx'
import Cost from './pages/dashboard/Cost.jsx'
import Terraform from './pages/dashboard/Terraform.jsx'
import Marketplace from './pages/dashboard/Marketplace.jsx'
import Chaos from './pages/dashboard/Chaos.jsx'
import Settings from './pages/dashboard/Settings.jsx'
import Workspaces from './pages/dashboard/Workspaces.jsx'
import Sessions from './pages/dashboard/Sessions.jsx'
import Observability from './pages/dashboard/Observability.jsx'
import Governance from './pages/dashboard/Governance.jsx'
import Fidelity from './pages/dashboard/Fidelity.jsx'
import { CloudIcon } from './icons.jsx'

function NotFound() {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center px-6 text-center">
      <CloudIcon className="h-12 w-12 text-stone-300 dark:text-stone-600" />
      <h1 className="mt-4 text-2xl font-semibold text-stone-900 dark:text-stone-50">Dashboard page not found</h1>
      <p className="mt-2 max-w-sm text-stone-600 dark:text-stone-400">
        This route is not part of the Nimbus enterprise dashboard.
      </p>
      <Link to="/dashboard" className="btn-primary mt-6">
        Back to the dashboard
      </Link>
    </div>
  )
}

// When auth is enabled, render login in place so every protected dashboard
// route works both during client navigation and after a cold browser load.
function RequireAuth({ children }) {
  const { loading, enabled, principal } = useAuth()
  if (loading) {
    return (
      <div className="flex min-h-screen items-center justify-center text-sm text-stone-500 dark:text-stone-400">
        Loading…
      </div>
    )
  }
  if (enabled && !principal) return <Login />
  return children
}

function FeatureGateRoute({ flags, name, children }) {
  const features = useFeatures()
  if (!flags.every((flag) => features[flag] !== false)) return <FeatureDisabled name={name} />
  return children
}

function destination(path) {
  return SIDE_MENU_DESTINATIONS.find((item) => item.path === path)
}

export default function App() {
  return (
    <AuthProvider>
      <FeaturesProvider>
        <Routes>
          <Route path="/" element={<Navigate to="/dashboard" replace />} />
          <Route path="/login" element={<Login />} />
          <Route path="/conformance" element={<Conformance />} />
          <Route
            path="/dashboard"
            element={
              <RequireAuth>
                <DashboardLayout />
              </RequireAuth>
            }
          >
            <Route index element={<Navigate to="overview" replace />} />
            <Route path="overview" element={<FeatureGateRoute flags={routeFeatures(destination('overview'))} name="Overview"><Overview /></FeatureGateRoute>} />
            <Route path="resources" element={<FeatureGateRoute flags={routeFeatures(destination('resources'))} name="Resources"><Resources /></FeatureGateRoute>} />
            <Route path="topology" element={<FeatureGateRoute flags={routeFeatures(destination('topology'))} name="Topology"><Topology /></FeatureGateRoute>} />
            <Route path="services" element={<FeatureGateRoute flags={routeFeatures(destination('services'))} name="Services"><Services /></FeatureGateRoute>} />
            <Route path="requests" element={<FeatureGateRoute flags={routeFeatures(destination('requests'))} name="Requests"><Requests /></FeatureGateRoute>} />
            <Route path="observability" element={<FeatureGateRoute flags={routeFeatures(destination('observability'))} name="Observability"><Observability /></FeatureGateRoute>} />
            <Route path="governance" element={<FeatureGateRoute flags={routeFeatures(destination('governance'))} name="Governance"><Governance /></FeatureGateRoute>} />
            <Route path="fidelity" element={<FeatureGateRoute flags={routeFeatures(destination('fidelity'))} name="Fidelity"><Fidelity /></FeatureGateRoute>} />
            <Route path="sessions" element={<FeatureGateRoute flags={routeFeatures(destination('sessions'))} name="Sessions"><Sessions /></FeatureGateRoute>} />
            <Route path="sessions/:sessionId" element={<FeatureGateRoute flags={routeFeatures(destination('sessions'))} name="Sessions"><Sessions /></FeatureGateRoute>} />
            <Route path="cost" element={<FeatureGateRoute flags={routeFeatures(destination('cost'))} name="Cost"><Cost /></FeatureGateRoute>} />
            <Route path="terraform" element={<FeatureGateRoute flags={routeFeatures(destination('terraform'))} name="Terraform"><Terraform /></FeatureGateRoute>} />
            <Route path="marketplace" element={<FeatureGateRoute flags={routeFeatures(destination('marketplace'))} name="Module Marketplace"><Marketplace /></FeatureGateRoute>} />
            <Route path="chaos" element={<FeatureGateRoute flags={routeFeatures(destination('chaos'))} name="Chaos"><Chaos /></FeatureGateRoute>} />
            <Route path="workspaces" element={<FeatureGateRoute flags={routeFeatures(destination('workspaces'))} name="Workspaces"><Workspaces /></FeatureGateRoute>} />
            <Route path="settings" element={<FeatureGateRoute flags={routeFeatures(destination('settings'))} name="Settings"><Settings /></FeatureGateRoute>} />
          </Route>
          <Route path="*" element={<NotFound />} />
        </Routes>
      </FeaturesProvider>
    </AuthProvider>
  )
}
