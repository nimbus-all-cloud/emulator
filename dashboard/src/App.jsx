import { Link, Navigate, Route, Routes } from 'react-router-dom'
import { AuthProvider, useAuth } from './auth.jsx'
import { FeatureDisabled, FeaturesProvider, useFeature } from './features.jsx'
import Login from './pages/Login.jsx'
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

function FeatureGateRoute({ flag, name, children }) {
  const enabled = useFeature(flag)
  if (!enabled) return <FeatureDisabled name={name} />
  return children
}

export default function App() {
  return (
    <AuthProvider>
      <FeaturesProvider>
        <Routes>
          <Route path="/" element={<Navigate to="/dashboard" replace />} />
          <Route path="/login" element={<Login />} />
          <Route
            path="/dashboard"
            element={
              <RequireAuth>
                <DashboardLayout />
              </RequireAuth>
            }
          >
            <Route index element={<Navigate to="overview" replace />} />
            <Route path="overview" element={<Overview />} />
            <Route path="resources" element={<Resources />} />
            <Route
              path="topology"
              element={
                <FeatureGateRoute flag="dashboard_topology" name="Topology">
                  <Topology />
                </FeatureGateRoute>
              }
            />
            <Route path="services" element={<Services />} />
            <Route path="requests" element={<Requests />} />
            <Route path="observability" element={<Observability />} />
            <Route path="governance" element={<Governance />} />
            <Route path="fidelity" element={<Fidelity />} />
            <Route path="sessions" element={<Sessions />} />
            <Route path="sessions/:sessionId" element={<Sessions />} />
            <Route path="cost" element={<Cost />} />
            <Route
              path="terraform"
              element={
                <FeatureGateRoute flag="dashboard_terraform_import" name="Terraform">
                  <Terraform />
                </FeatureGateRoute>
              }
            />
            <Route
              path="marketplace"
              element={
                <FeatureGateRoute flag="dashboard_marketplace" name="Module Marketplace">
                  <Marketplace />
                </FeatureGateRoute>
              }
            />
            <Route path="chaos" element={<Chaos />} />
            <Route path="workspaces" element={<Workspaces />} />
            <Route path="settings" element={<Settings />} />
          </Route>
          <Route path="*" element={<NotFound />} />
        </Routes>
      </FeaturesProvider>
    </AuthProvider>
  )
}
