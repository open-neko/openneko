@description('The name of the runner app.')
param name string

@description('The region of the runner app.')
param location string

@description('The Container Apps environment of the runner. Only web reaches it.')
param environmentId string

@description('The image of the runner.')
param image string

@description('The folder for the turn folders.')
param agentRuns string

@secure()
@description('The secret that web and the runner share.')
param runnerSecret string

resource runner 'Microsoft.App/containerApps@2024-03-01' = {
  name: name
  location: location
  properties: {
    environmentId: environmentId
    workloadProfileName: 'Consumption'
    configuration: {
      activeRevisionsMode: 'Single'
      ingress: {
        external: false
        transport: 'tcp'
        targetPort: 8095
        exposedPort: 8095
      }
      secrets: [
        {
          name: 'runner-secret'
          value: runnerSecret
        }
      ]
    }
    template: {
      terminationGracePeriodSeconds: 30
      containers: [
        {
          name: 'runner'
          image: image
          args: [
            'runner'
          ]
          resources: {
            cpu: json('1')
            memory: '2Gi'
          }
          env: [
            {
              name: 'OPENNEKO_RUNNER_ADDR'
              value: '0.0.0.0:8095'
            }
            {
              name: 'OPENNEKO_AGENT_RUNS_DIR'
              value: agentRuns
            }
            {
              name: 'OPENNEKO_RUNNER_SECRET'
              secretRef: 'runner-secret'
            }
          ]
        }
      ]
      scale: {
        minReplicas: 1
        maxReplicas: 3
      }
    }
  }
}
