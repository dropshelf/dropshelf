import { useParams } from 'react-router'

export default function Update() {
  const { slug } = useParams()
  return <h1 className="text-xl font-semibold">Update {slug}</h1>
}
